package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devdisk"
)

const (
	diskCommandName = "omniview-dev disk"
	// areasName is the areas command, its JSON field and its policy key.
	areasName = "areas"
	// tablePadding is the space between table columns.
	tablePadding = 2
	// diskSnapshotMaxAge is how old a scan may be before prune scans again.
	diskSnapshotMaxAge = time.Hour
	// diskProgressInterval limits --progress to about ten lines a second.
	diskProgressInterval = 100 * time.Millisecond
	// noSnapshotCode tells a client to run a scan first.
	noSnapshotCode = "no_snapshot"
)

type diskFlags struct {
	areas, ids                                             []string
	tier                                                   string
	machine, progress, offline, apply, includeReview, auto bool
}

func newDiskCommand() *cobra.Command {
	group := &cobra.Command{Use: "disk", Short: "Find and reclaim the disk space that development writes"}
	group.AddCommand(newDiskScanCommand(), newDiskStatusCommand(), newDiskListCommand(), newDiskPruneCommand(),
		newDiskPolicyCommand(), newDiskAreasCommand())
	return group
}

func newDiskScanCommand() *cobra.Command {
	var flags diskFlags
	cmd := &cobra.Command{Use: "scan", Short: "Measure the areas and save the result", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			env, err := openDiskEnv(ctx, cmd, flags)
			if err != nil {
				return diskFailure(err)
			}
			report, err := scanDisk(ctx, cmd, env, flags.areas)
			if err != nil {
				return diskFailure(err)
			}
			return writeDiskReport(cmd.OutOrStdout(), report, flags.machine)
		}}
	cmd.Flags().StringArrayVar(&flags.areas, "area", nil, "scan only this area (repeatable); other areas keep their last result")
	addDiskScanFlags(cmd, &flags)
	return cmd
}

func newDiskStatusCommand() *cobra.Command {
	var flags diskFlags
	cmd := &cobra.Command{Use: "status", Short: "Show the last scan and the free space now, without scanning", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			report, err := loadDiskReport()
			if err != nil {
				return diskFailure(err)
			}
			return writeDiskReport(cmd.OutOrStdout(), report, flags.machine)
		}}
	cmd.Flags().BoolVar(&flags.machine, "json", false, "machine-readable result")
	return cmd
}

func newDiskListCommand() *cobra.Command {
	var flags diskFlags
	cmd := &cobra.Command{Use: "list", Short: "List the items of the last scan", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tier := devdisk.Tier(flags.tier)
			if tier != "" && tier != devdisk.TierSafe && tier != devdisk.TierReview && tier != devdisk.TierKeep {
				return controlUsage("--tier must be safe, review or keep")
			}
			for _, id := range flags.areas {
				if !slices.Contains(diskAreaIDs(), id) {
					return controlUsage("unknown disk area; see " + diskCommandName + " areas")
				}
			}
			report, err := loadDiskReport()
			if err != nil {
				return diskFailure(err)
			}
			report.Areas = slices.DeleteFunc(report.Areas, func(area devdisk.AreaReport) bool {
				return len(flags.areas) != 0 && !slices.Contains(flags.areas, area.ID)
			})
			if tier != "" {
				for i := range report.Areas {
					report.Areas[i].Items = slices.DeleteFunc(report.Areas[i].Items, func(item devdisk.Item) bool { return item.Tier != tier })
				}
			}
			if flags.machine {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
			}
			return writeDiskItems(cmd.OutOrStdout(), report)
		}}
	cmd.Flags().StringArrayVar(&flags.areas, "area", nil, "list only this area (repeatable)")
	cmd.Flags().StringVar(&flags.tier, "tier", "", "list only safe, review or keep items")
	cmd.Flags().BoolVar(&flags.machine, "json", false, "machine-readable result; area totals cover all tiers")
	return cmd
}

func newDiskPruneCommand() *cobra.Command {
	var flags diskFlags
	cmd := &cobra.Command{Use: "prune", Short: "Plan the removal of items; --apply removes them", Args: cobra.NoArgs,
		Long: `Plan the removal of items. Nothing is removed without --apply.

With no --area and no --item, every safe item is selected. --area selects the
safe items of an area and --item adds one item. A review item is removed only
when --item names it and --include-review is set. Keep items are never removed.
The command scans first when the last scan is over an hour old, except with --item.`,
		RunE: func(cmd *cobra.Command, _ []string) error { return runDiskPrune(cmd, flags) }}
	cmd.Flags().StringArrayVar(&flags.areas, "area", nil, "select the safe items of this area (repeatable)")
	cmd.Flags().StringArrayVar(&flags.ids, "item", nil, "select this item ID from disk list (repeatable)")
	cmd.Flags().BoolVar(&flags.includeReview, "include-review", false, "allow the named review items")
	cmd.Flags().BoolVar(&flags.auto, "auto", false, "safe items of the policy autoAreas; needs autoPrune")
	cmd.Flags().BoolVar(&flags.apply, "apply", false, "remove the selected items")
	addDiskScanFlags(cmd, &flags)
	return cmd
}

func addDiskScanFlags(cmd *cobra.Command, flags *diskFlags) {
	cmd.Flags().BoolVar(&flags.offline, "offline", false, "do not ask GitHub")
	cmd.Flags().BoolVar(&flags.machine, "json", false, "machine-readable result")
	cmd.Flags().BoolVar(&flags.progress, "progress", false, "write progress as JSON lines to stderr")
}

func runDiskPrune(cmd *cobra.Command, flags diskFlags) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	env, err := openDiskEnv(ctx, cmd, flags)
	if err != nil {
		return diskFailure(err)
	}
	// Refuse before the scan, which can take minutes.
	if flags.auto && !env.Policy.AutoPrune {
		return diskFailure(devdisk.ErrAutoDisabled)
	}
	known := diskAreaIDs()
	for _, id := range flags.areas {
		if !slices.Contains(known, id) {
			return diskFailure(devdisk.ErrUnknownArea)
		}
	}
	report, err := devdisk.LoadSnapshot(env.StateDir)
	// Item IDs come from the saved scan, so a new scan must not replace it.
	if len(flags.ids) == 0 {
		needed := flags.areas
		if len(needed) == 0 {
			needed = known
		}
		if err != nil || diskReportStale(report, needed, env.Now) {
			report, err = scanDisk(ctx, cmd, env, flags.areas)
		}
	}
	if err != nil {
		return diskFailure(err)
	}
	result, err := devdisk.Prune(ctx, env, report, devdisk.Selection{
		Areas: flags.areas, IDs: flags.ids, IncludeReview: flags.includeReview, Auto: flags.auto, Apply: flags.apply,
	})
	// An apply that stops early still reports what it removed.
	if err != nil && len(result.Outcomes) == 0 {
		return diskFailure(err)
	}
	out := cmd.OutOrStdout()
	var writeErr error
	if flags.machine {
		writeErr = json.NewEncoder(out).Encode(result)
	} else {
		writeErr = writeDiskPrune(out, result, flags)
	}
	switch {
	case writeErr != nil:
		return diskFailure(writeErr)
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(cmd.ErrOrStderr(), "canceled: the prune was interrupted")
		return commandExit(exitInterrupted)
	case err != nil:
		fmt.Fprintf(cmd.ErrOrStderr(), "operation_failed: %v\n", err)
		return commandExit(exitOperation)
	case slices.ContainsFunc(result.Outcomes, func(o devdisk.Outcome) bool { return o.Status == "failed" }):
		return commandExit(exitOperation)
	}
	return nil
}

func diskReportStale(report devdisk.Report, areas []string, now time.Time) bool {
	return slices.ContainsFunc(areas, func(id string) bool {
		i := slices.IndexFunc(report.Areas, func(area devdisk.AreaReport) bool { return area.ID == id })
		return i < 0 || now.Sub(report.Areas[i].ScannedAt) > diskSnapshotMaxAge
	})
}

func openDiskEnv(ctx context.Context, cmd *cobra.Command, flags diskFlags) (*devdisk.Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	var progress func(devdisk.Event)
	if flags.progress {
		progress = diskProgress(cmd.ErrOrStderr())
	}
	return devdisk.NewEnv(ctx, home, flags.offline, progress)
}

// diskProgress writes events as JSON lines. It drops events that come too fast,
// but never the last event of a phase, which has no area.
func diskProgress(out io.Writer) func(devdisk.Event) {
	var mu sync.Mutex
	var last time.Time
	encoder := json.NewEncoder(out)
	return func(event devdisk.Event) {
		mu.Lock()
		defer mu.Unlock()
		if now := time.Now(); event.Area == "" || now.Sub(last) >= diskProgressInterval {
			last = now
			// run reports a failed diagnostic write through the exit status.
			_ = encoder.Encode(event)
		}
	}
}

func scanDisk(ctx context.Context, cmd *cobra.Command, env *devdisk.Env, areas []string) (devdisk.Report, error) {
	report, err := devdisk.Scan(ctx, env, areas)
	// A full disk must not stop the tool that frees it.
	if errors.Is(err, devdisk.ErrNotSaved) {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: %v\n", err)
		return report, nil
	}
	return report, err
}

// loadDiskReport reads the saved scan with the free space as it is now.
func loadDiskReport() (devdisk.Report, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return devdisk.Report{}, fmt.Errorf("find the home directory: %w", err)
	}
	report, err := devdisk.LoadSnapshot(devdisk.StateDir(home))
	if err != nil {
		return devdisk.Report{}, err
	}
	report.Volume, err = devdisk.ReadVolume(home)
	return report, err
}

func diskFailure(err error) error {
	var typed *devcontract.Error
	switch {
	case errors.As(err, &typed):
		return typed
	case errors.Is(err, context.Canceled):
		return devcontract.Fail(exitInterrupted, "canceled", "the disk command was interrupted")
	case errors.Is(err, devdisk.ErrNoSnapshot):
		return devcontract.Fail(exitInvalid, noSnapshotCode, "there is no saved disk scan; run "+diskCommandName+" scan")
	case errors.Is(err, devdisk.ErrUnknownArea):
		return devcontract.Fail(exitUsage, "usage", "unknown disk area; see "+diskCommandName+" areas")
	case errors.Is(err, devdisk.ErrUnknownItem):
		return devcontract.Fail(exitInvalid, "unknown_item", err.Error()+"; see "+diskCommandName+" list")
	case errors.Is(err, devdisk.ErrAutoDisabled):
		return devcontract.Fail(exitInvalid, "auto_prune_disabled", err.Error()+"; to allow it run "+diskCommandName+" policy set autoPrune=true")
	case errors.Is(err, devdisk.ErrPruneRunning):
		return devcontract.Fail(exitUnavailable, "prune_running", err.Error())
	}
	return devcontract.Fail(exitOperation, "operation_failed", err.Error())
}

func diskAreaIDs() []string {
	var ids []string
	for _, provider := range devdisk.Providers() {
		ids = append(ids, provider.Area().ID)
	}
	return ids
}

func writeDiskReport(out io.Writer, report devdisk.Report, machine bool) error {
	if machine {
		return json.NewEncoder(out).Encode(report)
	}
	table := tabwriter.NewWriter(out, 0, 0, tablePadding, ' ', 0)
	fmt.Fprintln(table, "AREA\tSIZE\tSAFE\tREVIEW")
	for _, area := range report.Areas {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", area.ID, diskSize(area.Bytes), diskSize(area.Safe), diskSize(area.Review))
	}
	fmt.Fprintf(table, "total\t%s\t%s\t%s\n", diskSize(report.Bytes), diskSize(report.Safe), diskSize(report.Review))
	if err := table.Flush(); err != nil {
		return err
	}
	for _, area := range report.Areas {
		if area.Error != "" {
			fmt.Fprintf(out, "Error in %s: %s\n", area.ID, area.Error)
		}
	}
	next := diskCommandName + " list"
	switch {
	case report.Safe > 0:
		next = diskCommandName + " prune"
	case report.Review > 0:
		next += " --tier review"
	}
	_, err := fmt.Fprintf(out, "Free: %s of %s. Scanned %s.\nNext: %s\n",
		diskSize(report.Volume.Free), diskSize(report.Volume.Total), report.GeneratedAt.Local().Format(time.DateTime), next)
	return err
}

func writeDiskItems(out io.Writer, report devdisk.Report) error {
	table := tabwriter.NewWriter(out, 0, 0, tablePadding, ' ', 0)
	fmt.Fprintln(table, "TIER\tSIZE\tRECLAIM\tID")
	for _, area := range report.Areas {
		for _, item := range area.Items {
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", item.Tier, diskSize(item.Bytes), diskSize(item.Reclaimable), item.ID)
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "Next: %s prune\n", diskCommandName)
	return err
}

func writeDiskPrune(out io.Writer, result devdisk.PruneResult, flags diskFlags) error {
	table := tabwriter.NewWriter(out, 0, 0, tablePadding, ' ', 0)
	fmt.Fprintln(table, "STATUS\tSIZE\tACTION\tID")
	for _, o := range result.Outcomes {
		id := o.ID
		if o.Error != "" {
			id += " (" + o.Error + ")"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", o.Status, diskSize(o.Freed), o.Action, id)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if result.Applied {
		_, err := fmt.Fprintf(out, "Freed %s. Free: %s.\nNext: %s scan\n", diskSize(result.Freed), diskSize(result.Volume.Free), diskCommandName)
		return err
	}
	next := []string{diskCommandName, "prune"}
	for _, id := range flags.areas {
		next = append(next, "--area", shellWord(id))
	}
	for _, id := range flags.ids {
		next = append(next, "--item", shellWord(id))
	}
	if flags.includeReview {
		next = append(next, "--include-review")
	}
	if flags.auto {
		next = append(next, "--auto")
	}
	_, err := fmt.Fprintf(out, "Dry run: nothing was removed. It would free %s. Free now: %s.\nNext: %s --apply\n",
		diskSize(result.Freed), diskSize(result.Volume.Free), strings.Join(next, " "))
	return err
}

// shellWord quotes a value so a person can paste it into a shell.
func shellWord(value string) string {
	if !strings.ContainsAny(value, " \t\n'\"\\$`&|;<>()*?[]{}#~!") {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func diskSize(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	value, unit := float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

func newDiskAreasCommand() *cobra.Command {
	var machine bool
	cmd := &cobra.Command{Use: areasName, Short: "List the areas the disk tool watches", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var areas []devdisk.Area
			for _, provider := range devdisk.Providers() {
				areas = append(areas, provider.Area())
			}
			out := cmd.OutOrStdout()
			if machine {
				return json.NewEncoder(out).Encode(map[string]any{schemaVersionKey: devdisk.SchemaVersion, areasName: areas})
			}
			table := tabwriter.NewWriter(out, 0, 0, tablePadding, ' ', 0)
			fmt.Fprintln(table, "ID\tTITLE\tDESCRIPTION")
			for _, area := range areas {
				fmt.Fprintf(table, "%s\t%s\t%s\n", area.ID, area.Title, area.Description)
			}
			return table.Flush()
		}}
	cmd.Flags().BoolVar(&machine, "json", false, "machine-readable result")
	return cmd
}

func newDiskPolicyCommand() *cobra.Command {
	var machine bool
	group := &cobra.Command{Use: "policy", Short: "Show or change what is safe and what is pruned automatically", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, policy, err := loadDiskPolicy()
			if err != nil {
				return diskFailure(err)
			}
			return writeDiskPolicy(cmd.OutOrStdout(), policy, machine)
		}}
	group.PersistentFlags().BoolVar(&machine, "json", false, "machine-readable result")
	group.AddCommand(&cobra.Command{Use: "set KEY=VALUE...", Short: "Change policy values",
		Long: `Change policy values. Keys are the JSON names that "disk policy --json" shows.
Sizes accept units such as 100GB or 100GiB. autoAreas is a comma-separated list
of area IDs. areas is a JSON array of custom areas.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return controlUsage("expected disk policy set KEY=VALUE...")
			}
			stateDir, policy, err := loadDiskPolicy()
			if err != nil {
				return diskFailure(err)
			}
			for _, arg := range args {
				if err = setDiskPolicy(&policy, arg); err != nil {
					return err
				}
			}
			if err = policy.Validate(); err != nil {
				return devcontract.Fail(exitInvalid, "invalid_policy", err.Error())
			}
			if err = devdisk.SavePolicy(stateDir, policy); err != nil {
				return diskFailure(err)
			}
			return writeDiskPolicy(cmd.OutOrStdout(), policy, machine)
		}})
	return group
}

func loadDiskPolicy() (string, devdisk.Policy, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", devdisk.Policy{}, fmt.Errorf("find the home directory: %w", err)
	}
	stateDir := devdisk.StateDir(home)
	policy, err := devdisk.LoadPolicy(stateDir)
	return stateDir, policy, err
}

func writeDiskPolicy(out io.Writer, policy devdisk.Policy, machine bool) error {
	encoder := json.NewEncoder(out)
	if !machine {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(policy)
}

func setDiskPolicy(policy *devdisk.Policy, assignment string) error {
	key, value, found := strings.Cut(assignment, "=")
	if !found {
		return controlUsage("expected KEY=VALUE")
	}
	var err error
	switch key {
	case "repositories":
		policy.Repositories = value
	case "autoPrune":
		policy.AutoPrune, err = strconv.ParseBool(value)
	case "autoAreas":
		policy.AutoAreas = []string{}
		known := diskAreaIDs()
		for id := range strings.SplitSeq(value, ",") {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			if !slices.Contains(known, id) {
				return diskFailure(devdisk.ErrUnknownArea)
			}
			policy.AutoAreas = append(policy.AutoAreas, id)
		}
	case "scanMinutes":
		policy.ScanMinutes, err = strconv.Atoi(value)
	case "lowSpaceBytes":
		policy.LowSpaceBytes, err = parseDiskSize(value)
	case "cacheMaxAgeHours":
		policy.CacheMaxAgeHours, err = strconv.Atoi(value)
	case "cacheMaxBytes":
		policy.CacheMaxBytes, err = parseDiskSize(value)
	case "worktreeIdleHours":
		policy.WorktreeIdleHours, err = strconv.Atoi(value)
	case "requireRelease":
		policy.RequireRelease, err = strconv.ParseBool(value)
	case "sessionMaxAgeDays":
		policy.SessionMaxAgeDays, err = strconv.Atoi(value)
	case areasName:
		areas := []devdisk.CustomArea{}
		decoder := json.NewDecoder(bytes.NewReader([]byte(value)))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&areas)
		policy.Areas = areas
	default:
		return controlUsage("unknown policy key; valid keys: repositories autoPrune autoAreas scanMinutes lowSpaceBytes cacheMaxAgeHours cacheMaxBytes worktreeIdleHours requireRelease sessionMaxAgeDays areas")
	}
	if err != nil {
		return devcontract.Fail(exitInvalid, "invalid_policy", "invalid value for "+key)
	}
	return nil
}

// parseDiskSize reads a byte count with an optional decimal or binary unit.
func parseDiskSize(value string) (int64, error) {
	number := strings.TrimRight(value, "bBiIkKmMgGtT")
	units := map[string]float64{
		"": 1, "b": 1,
		"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, //nolint:mnd // The table defines the units.
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40, //nolint:mnd // The table defines the units.
	}
	factor, known := units[strings.ToLower(value[len(number):])]
	amount, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
	size := amount * factor
	if !known || err != nil || !(size >= 0 && size < math.MaxInt64) {
		return 0, errors.New("invalid size")
	}
	return int64(size), nil
}

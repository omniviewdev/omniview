package devoutputs

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Conflict describes one exact producer boundary. It never grants permission to
// delete, adopt, or overwrite bytes, and never attributes changes to a process.
type Conflict struct {
	Code           string       `json:"code"`
	Producer       Producer     `json:"producer"`
	Consumer       string       `json:"consumer"`
	Target         string       `json:"target"`
	Ownership      string       `json:"ownership"`
	Phase          string       `json:"phase"`
	MetadataPath   string       `json:"metadataPath,omitempty"`
	Stage          string       `json:"stage,omitempty"`
	Backup         string       `json:"backup,omitempty"`
	PreservedAt    string       `json:"preservedAt,omitempty"`
	TargetState    string       `json:"targetState,omitempty"`
	WriterPending  bool         `json:"writerPending,omitempty"`
	ChangedPaths   []string     `json:"changedPaths,omitempty"`
	MoreChanges    bool         `json:"moreChanges,omitempty"`
	Differences    []Difference `json:"differences,omitempty"`
	LifecyclePhase string       `json:"lifecyclePhase,omitempty"`
	NextCommands   [][]string   `json:"nextCommands,omitempty"`
	Guidance       string       `json:"guidance"`
	cause          error
}

// Difference exposes file kinds, not hashes, contents, or writer attribution.
type Difference struct {
	Path         string `json:"path"`
	ActualKind   string `json:"actualKind"`
	ExpectedKind string `json:"expectedKind"`
}

func (c *Conflict) Error() string {
	detail := ""
	if c.cause != nil {
		detail = ": " + c.cause.Error()
	}
	message := fmt.Sprintf("%s: %s producer %s at %s (%s, %s)%s; %s", c.Code, c.Producer, c.Consumer, c.Target, c.Ownership, c.Phase, detail, c.Guidance)
	var messageSb48 strings.Builder
	for _, argv := range c.NextCommands {
		quoted := make([]string, len(argv))
		for i, arg := range argv {
			quoted[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
		}
		messageSb48.WriteString("\n" + strings.Join(quoted, " "))
	}
	message += messageSb48.String()
	return message
}
func (c *Conflict) Unwrap() error { return c.cause }

// namedChanges is how many differing paths a refusal names; the conflict itself lists up to twelve.
const namedChanges = 3

// changes names the first namedChanges paths found different from what was recorded, with what was found there, and says how many more there are.
func (c *Conflict) changes() string {
	shown := c.Differences[:min(namedChanges, len(c.Differences))]
	names := make([]string, 0, len(shown)+1)
	for _, d := range shown {
		found := d.ActualKind + ", expected " + d.ExpectedKind
		if d.ActualKind == d.ExpectedKind {
			found = d.ActualKind + " changed"
		}
		names = append(names, fmt.Sprintf("%q (%s)", d.Path, found))
	}
	if more := len(c.Differences) - len(shown); more > 0 || c.MoreChanges {
		plus := ""
		if c.MoreChanges {
			plus = "+"
		}
		names = append(names, fmt.Sprintf("and %d%s more", more, plus))
	}
	return strings.Join(names, ", ")
}

func conflict(spec specification, ownership, phase string, actual, expected snapshot, cause error) *Conflict {
	c := &Conflict{Code: "ownership_conflict", Producer: spec.Kind, Consumer: spec.Consumer, Target: spec.Target, Ownership: ownership, Phase: phase, cause: cause,
		Guidance: "Inspect with workspace ownership. Stop with workspace down and stop external writers before any repair. Do not adopt or delete unknown files."}
	if actual == nil {
		var substitution *pathConflict
		if errors.As(cause, &substitution) {
			c.ChangedPaths = []string{substitution.Path}
			c.Differences = []Difference{{Path: substitution.Path, ActualKind: substitution.ActualKind, ExpectedKind: substitution.ExpectedKind}}
		}
		return c
	}
	if len(actual) == 0 {
		c.TargetState = absentKind
		c.Guidance += " The entire output is absent; there is nothing to preserve."
		if dependencyBoundary(spec.Kind) {
			c.Guidance += " Inspect the recorded installation and recompose while stopped; do not create an empty replacement."
		} else {
			c.Guidance += " Review staged and unstaged deletions at the target. Restore only intended missing tracked files from the verified commit before retrying; do not overwrite index changes."
		}
	} else {
		c.TargetState = "present"
		if spec.Kind != loaderFiles {
			c.Guidance += " Preserve the entire boundary only after outstanding writes and publications finish. Use an unused child of a private, canonical directory outside the collection and profile on the same filesystem for workspace reconcile-output."
		}
	}
	paths := map[string]bool{}
	for p, v := range actual {
		if expected[p] != v {
			paths[p] = true
		}
	}
	for p, v := range expected {
		if v.Kind != absentKind && actual[p] != v {
			paths[p] = true
		}
	}
	names := make([]string, 0, len(paths))
	for p := range paths {
		names = append(names, p)
	}
	sort.Slice(names, func(i, j int) bool {
		left, right := actual[names[i]].Kind == "directory" || names[i] == ".", actual[names[j]].Kind == "directory" || names[j] == "."
		if left != right {
			return !left
		}
		return names[i] < names[j]
	})
	c.MoreChanges = len(names) > 12
	if len(names) > 12 {
		names = names[:12]
	}
	for _, p := range names {
		path := filepath.Join(spec.Target, p)
		c.ChangedPaths = append(c.ChangedPaths, path)
		a, e := actual[p].Kind, expected[p].Kind
		if a == "" {
			a = absentKind
		}
		if e == "" {
			e = absentKind
		}
		c.Differences = append(c.Differences, Difference{Path: path, ActualKind: a, ExpectedKind: e})
	}
	return c
}
func entryConflict(entry *outputEntry, phase string, actual snapshot, cause error) *Conflict {
	c := conflict(entry.Spec, "owned", phase, actual, physical(entry.Expected), cause)
	c.WriterPending = len(entry.Live) != 0
	if c.WriterPending {
		c.Guidance = "A writer receipt remains. Stop external writers and use workspace down only for a running managed owner. Only the owning writer can finalize its receipt after its entire process tree stops. A stopped status or missing PID is not retirement proof. If the owner is gone, keep the journal and bytes intact; use a fresh workspace rather than retrying down or reconcile-output."
	}
	if entry.Preservation != nil {
		c.PreservedAt = entry.Preservation.Path
		c.Guidance += " Retry with the original exact --preserve-at destination only."
	}
	if entry.Pending != nil {
		c.Stage = entry.Pending.Directory
		c.Backup = entry.Pending.Backup
		c.Phase = "publication:" + entry.Pending.Phase
		if entry.Preservation == nil {
			c.Guidance += " Publication is incomplete. Keep its stage and backup intact, and inspect ownership again after the producer stops."
		}
	}
	return c
}
func decorateConflict(s scope, err error) error {
	var c *Conflict
	if errors.As(err, &c) {
		c.MetadataPath = s.path
	}
	return err
}

func producerKind(value string) (Producer, error) {
	p := Producer(value)
	switch p {
	case Distribution, Bindings, Shims, YAMLWorker, modules, viteCache, loaderCache, typeCache:
		return p, nil
	}
	return "", fmt.Errorf("unsupported preservation producer: %s", value)
}

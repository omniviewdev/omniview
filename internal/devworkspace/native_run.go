package devworkspace

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func runNativeRemovalCommand(ctx context.Context, w Workspace, guards []GuardFile, options LaunchOptions, binary string, progress *removalProgress) error {
	if len(guards) == 0 {
		return devcontract.Fail(4, "native_profile_conflict", "native removal requires the canonical guarded transaction")
	}
	mapping := map[string]int{}
	files := make([]*os.File, 0, len(guards))
	for _, guard := range guards {
		if guard.File == nil || mapping[guard.Role] != 0 {
			return devcontract.Fail(4, "native_profile_conflict", "native removal guard capability is invalid")
		}
		switch guard.Role {
		case "uuid", "selected-state", "default-state":
		default:
			return devcontract.Fail(4, "native_profile_conflict", "native removal guard role is invalid")
		}
		files = append(files, guard.File)
		mapping[guard.Role] = len(files) + 2
	}
	if mapping["uuid"] == 0 {
		return devcontract.Fail(4, "native_profile_conflict", "native removal has no UUID guard")
	}
	encoded, err := json.Marshal(mapping)
	if err != nil {
		return err
	}
	deadline, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	command := exec.CommandContext(deadline, binary, "--remove-native-profile", w.ManifestPath)
	environment, err := workspaceEnvironment(os.Environ(), w, NewGeneration(), options)
	if err != nil {
		return err
	}
	command.Env = append(environment, "OMNIVIEW_NATIVE_PURGE_LOCK_FDS="+string(encoded))
	command.ExtraFiles = files
	log, err := openGeneratedLog(w, "native-removal.log")
	if err != nil {
		return err
	}
	const logBufferBytes = 64 << 10
	output := bufio.NewWriterSize(log, logBufferBytes)
	command.Stdout = output
	command.Stderr = output
	// Do not let a descendant holding a diagnostic pipe extend the callback
	// deadline indefinitely. A truncated pipe is not a successful purge.
	command.WaitDelay = time.Second
	progress.stage("remove native WebKit profile (40s deadline)")
	// ExtraFiles duplicates borrowed parent OFDs; this function never closes or
	// unlocks them. The native child validates/carries them through its callback.
	err = command.Run()
	logErr := errors.Join(output.Flush(), log.Close())
	if err != nil {
		hint := "; inspect private log " + launchPath(w, "native-removal.log")
		if deadline.Err() != nil {
			return devcontract.Fail(launchTimeoutExit, "timeout", "native removal callback did not complete before its deadline"+hint)
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code := exit.ExitCode()
			if code != 2 && code != 4 && code != 5 && code != 7 {
				code = 5
			}
			return devcontract.Fail(code, "native_profile_purge_failed", "native WebKit removal did not complete; source/state removal was not committed"+hint)
		}
		return errors.Join(err, logErr)
	}
	return logErr
}

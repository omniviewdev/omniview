package devserver

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxProblemMessage bounds the text of one problem: a compiler line is short,
// and a transform error that dumps a whole file must not travel in an event.
const maxProblemMessage = 1000

// goErrorRegex matches Go compiler error lines of the form:
//
//	./path/to/file.go:42:10: error message here
var goErrorRegex = regexp.MustCompile(`^(.+\.go):(\d+):(\d+):\s*(.+)$`)

// parseGoProblems parses Go compiler output into problems. Relative paths are
// resolved against the plugin source, which is where the build runs.
func parseGoProblems(output, devPath string) []Problem {
	var problems []Problem
	for line := range strings.SplitSeq(output, "\n") {
		matches := goErrorRegex.FindStringSubmatch(strings.TrimSpace(line))
		if matches == nil {
			continue
		}
		lineNumber, _ := strconv.Atoi(matches[2])
		column, _ := strconv.Atoi(matches[3])
		problems = append(problems, locatedProblem(logSourceGoBuild, devPath, matches[1], lineNumber, column, matches[4]))
	}
	return problems
}

// locatedProblem is an error at a place in a file. A relative file is resolved
// against devPath; its Location is the file relative to devPath when it is in
// it, and the absolute path when it is not.
func locatedProblem(source, devPath, file string, line, column int, message string) Problem {
	if !filepath.IsAbs(file) {
		file = filepath.Join(devPath, file)
	}
	file = filepath.Clean(file)
	shown := file
	if relative, err := filepath.Rel(devPath, file); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		shown = filepath.ToSlash(relative)
	}
	return Problem{
		Source:   source,
		Severity: SeverityError,
		File:     file,
		Location: shown + ":" + strconv.Itoa(line) + ":" + strconv.Itoa(column),
		Line:     line,
		Column:   column,
		Message:  clipProblem(message),
	}
}

// unlocatedProblem is an error that names no file: the first line of what the
// tool said, which is its own summary of the failure.
func unlocatedProblem(source, output string) Problem {
	message := ""
	for line := range strings.SplitSeq(output, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			message = trimmed
			break
		}
	}
	if message == "" {
		message = strings.TrimSpace(output)
	}
	return Problem{Source: source, Severity: SeverityError, File: "", Location: "", Line: 0, Column: 0, Message: clipProblem(message)}
}

func clipProblem(message string) string {
	message = strings.TrimSpace(message)
	if len(message) <= maxProblemMessage {
		return message
	}
	cut := maxProblemMessage
	for cut > 0 && !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + "…"
}

// sortProblems orders problems the way every reader shows them: errors before
// warnings, then by file, line and column (a problem with no file last), then
// by message.
func sortProblems(problems []Problem) {
	rank := func(severity string) int {
		if severity == SeverityError {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(problems, func(a, b Problem) int {
		if c := cmp.Compare(rank(a.Severity), rank(b.Severity)); c != 0 {
			return c
		}
		if (a.File == "") != (b.File == "") {
			if a.File == "" {
				return 1
			}
			return -1
		}
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Column, b.Column),
			cmp.Compare(a.Message, b.Message),
		)
	})
}

// ============================================================================
// Vite
// ============================================================================

var (
	// viteErrorRegex is the line Vite logs when it fails to transform or serve a
	// module (Vite 5 to 7, with or without the environment tag of Vite 6). The
	// group is the rest of the line: the error itself, or a heading such as
	// "Transform failed with 1 error:" whose location follows.
	viteErrorRegex = regexp.MustCompile(`\[vite\](?: \([a-z]+\))? (?:Internal server error|Pre-transform error):\s*(.*)$`)
	// viteFileRegex is the "File:" line of a Vite error frame.
	viteFileRegex = regexp.MustCompile(`^\s*File:\s*(.+?):(\d+):(\d+)\s*$`)
	// esbuildLocationRegex is esbuild's own location line inside a "Transform
	// failed" frame: /abs/file.tsx:5:14: ERROR: Expected ";" but found "x".
	esbuildLocationRegex = regexp.MustCompile(`^\s*(\S+):(\d+):(\d+):\s*(?:ERROR:\s*)?(.+)$`)
	// babelMessageRegex is the error line of a Babel transform:
	// /abs/App.tsx: Unexpected token (5:14), after an optional plugin tag.
	babelMessageRegex = regexp.MustCompile(`^(?:\[plugin:[^\]]+\]\s*)?(/\S+?):\s*(.+?)\s*\((\d+):(\d+)\)\s*$`)
	// viteUpdateRegex is a hot update or a page reload: the files it lists were
	// transformed again, so a problem they had is gone.
	viteUpdateRegex = regexp.MustCompile(`\[vite\](?: \([a-z]+\))? (?:hmr update|page reload|hmr invalidate)\s+(.+)$`)
	// viteRepeatRegex is the " (x3)" Vite appends to a line it repeats.
	viteRepeatRegex = regexp.MustCompile(`\s+\(x\d+\)$`)
)

// viteFrameLines bounds how far after its heading an error frame is read for
// the file it names: a frame is the heading, the plugin, the file and a few
// lines of code, then a stack.
const viteFrameLines = 40

// viteProblems follows the lines of one Vite process and keeps the problems it
// reports. Only a problem with a file is kept: a hot update of that file is how
// Vite says it holds no more, and a problem that names no file could never be
// cleared. It is not safe for concurrent use; the instance serialises it.
type viteProblems struct {
	devPath  string
	problems []Problem
	// pending is the frame being read: its message, waiting for its file.
	pending      *Problem
	pendingLines int
}

func newViteProblems(devPath string) *viteProblems {
	return &viteProblems{devPath: devPath, problems: nil, pending: nil, pendingLines: 0}
}

// consume reads one line of Vite's output and reports whether the problems
// changed.
func (v *viteProblems) consume(line string) bool {
	if matches := viteUpdateRegex.FindStringSubmatch(line); matches != nil {
		v.pending = nil
		return v.clear(matches[1])
	}
	if matches := viteErrorRegex.FindStringSubmatch(line); matches != nil {
		v.pending = &Problem{Source: logSourceVite, Severity: SeverityError, File: "", Location: "", Line: 0, Column: 0, Message: strings.TrimSpace(matches[1])}
		v.pendingLines = 0
		if babel := babelMessageRegex.FindStringSubmatch(v.pending.Message); babel != nil {
			return v.locate(babel[1], babel[3], babel[4], babel[2])
		}
		return false
	}
	if v.pending == nil {
		return false
	}
	v.pendingLines++
	if v.pendingLines > viteFrameLines {
		v.pending = nil
		return false
	}
	if matches := viteFileRegex.FindStringSubmatch(line); matches != nil {
		return v.locate(matches[1], matches[2], matches[3], v.pending.Message)
	}
	if strings.HasPrefix(v.pending.Message, "Transform failed") {
		if matches := esbuildLocationRegex.FindStringSubmatch(line); matches != nil {
			return v.locate(matches[1], matches[2], matches[3], matches[4])
		}
	}
	return false
}

// locate completes the pending frame at a file, and keeps it unless the same
// problem is already kept (Vite says a failure once when it pre-transforms a
// module and again when the window asks for it).
func (v *viteProblems) locate(file, line, column, message string) bool {
	v.pending = nil
	lineNumber, _ := strconv.Atoi(line)
	columnNumber, _ := strconv.Atoi(column)
	problem := locatedProblem(logSourceVite, v.devPath, file, lineNumber, columnNumber, message)
	if slices.Contains(v.problems, problem) {
		return false
	}
	// One problem per file: a file Vite fails again is the new failure.
	v.problems = slices.DeleteFunc(v.problems, func(kept Problem) bool { return kept.File == problem.File })
	v.problems = append(v.problems, problem)
	return true
}

// clear drops the problems of the files a hot update or a page reload lists:
// "/src/App.tsx, /src/App.css (x2)", paths relative to Vite's root.
func (v *viteProblems) clear(listed string) bool {
	changed := false
	for path := range strings.SplitSeq(viteRepeatRegex.ReplaceAllString(strings.TrimSpace(listed), ""), ",") {
		path = "/" + strings.TrimPrefix(strings.TrimSpace(path), "/")
		if path == "/" {
			continue
		}
		before := len(v.problems)
		v.problems = slices.DeleteFunc(v.problems, func(kept Problem) bool {
			return strings.HasSuffix(filepath.ToSlash(kept.File), path)
		})
		changed = changed || len(v.problems) != before
	}
	return changed
}

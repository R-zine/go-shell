package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name string
		line string
		want []string
	}{
		{name: "empty", line: "", want: []string{}},
		{name: "whitespace only", line: " \t\u2003 ", want: []string{}},
		{name: "repeated whitespace", line: "  command   first\tsecond  ", want: []string{"command", "first", "second"}},
		{name: "single quotes", line: "command 'two words'", want: []string{"command", "two words"}},
		{name: "double quotes", line: `command "two words"`, want: []string{"command", "two words"}},
		{name: "empty quoted arguments", line: `command "" ''`, want: []string{"command", "", ""}},
		{name: "adjacent quoted text", line: `command pre"middle"post`, want: []string{"command", "premiddlepost"}},
		{name: "escaped whitespace", line: `command one\ two`, want: []string{"command", "one two"}},
		{name: "escaped quote", line: `command \"quoted\"`, want: []string{"command", `"quoted"`}},
		{name: "escaped quote inside double quotes", line: `command "say \"hello\""`, want: []string{"command", `say "hello"`}},
		{name: "unquoted Windows path", line: `command C:\Program\Files\tool.exe`, want: []string{"command", `C:\Program\Files\tool.exe`}},
		{name: "quoted Windows path", line: `command "C:\Program Files\tool.exe"`, want: []string{"command", `C:\Program Files\tool.exe`}},
		{name: "UNC path", line: `command "\\server\share\some file"`, want: []string{"command", `\\server\share\some file`}},
		{name: "trailing backslash", line: `command C:\temp\`, want: []string{"command", `C:\temp\`}},
		{name: "unicode", line: `command "Добрий день"`, want: []string{"command", "Добрий день"}},
		{name: "operators remain literal", line: `command left | right > output`, want: []string{"command", "left", "|", "right", ">", "output"}},
		{name: "variables remain literal", line: `command $HOME %PATH%`, want: []string{"command", "$HOME", "%PATH%"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseArgs(test.line)
			if err != nil {
				t.Fatalf("parseArgs(%q) returned unexpected error: %v", test.line, err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseArgs(%q) = %#v, want %#v", test.line, got, test.want)
			}
		})
	}
}

func TestParseArgsRejectsUnterminatedQuotes(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "single", line: "command 'unfinished"},
		{name: "double", line: `command "unfinished`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args, err := parseArgs(test.line)
			if err == nil {
				t.Fatalf("parseArgs(%q) = %#v, want an error", test.line, args)
			}
			if !strings.Contains(err.Error(), "unterminated") {
				t.Fatalf("parseArgs(%q) error = %q, want an unterminated-quote error", test.line, err)
			}
		})
	}
}

func TestTrimLineEnding(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{name: "LF", line: "command\n", want: "command"},
		{name: "CRLF", line: "command\r\n", want: "command"},
		{name: "CR", line: "command\r", want: "command"},
		{name: "no ending", line: "command", want: "command"},
		{name: "empty", line: "", want: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := trimLineEnding(test.line); got != test.want {
				t.Fatalf("trimLineEnding(%q) = %q, want %q", test.line, got, test.want)
			}
		})
	}
}

func TestReadLineDoesNotConsumeChildInput(t *testing.T) {
	input := strings.NewReader("command\r\nchild input\n")
	line, err := readLine(input)
	if err != nil {
		t.Fatalf("readLine returned unexpected error: %v", err)
	}
	if line != "command\r\n" {
		t.Fatalf("readLine returned %q, want command line", line)
	}

	remaining, err := io.ReadAll(input)
	if err != nil {
		t.Fatalf("read remaining input: %v", err)
	}
	if got, want := string(remaining), "child input\n"; got != want {
		t.Fatalf("remaining input = %q, want %q", got, want)
	}
}

func TestReadLineReturnsPartialLineAtEOF(t *testing.T) {
	line, err := readLine(strings.NewReader("final command"))
	if !errors.Is(err, io.EOF) {
		t.Fatalf("readLine error = %v, want EOF", err)
	}
	if line != "final command" {
		t.Fatalf("readLine returned %q, want %q", line, "final command")
	}
}

func TestReadLineStopsAfterNoProgress(t *testing.T) {
	input := &emptyReader{}
	line, err := readLine(input)
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("readLine returned (%q, %v), want no-progress error", line, err)
	}
	if input.reads != 100 {
		t.Fatalf("readLine attempted %d empty reads, want 100", input.reads)
	}
}

func TestParseExit(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantExit   bool
		wantStatus int
		wantError  bool
	}{
		{name: "default", wantExit: true, wantStatus: 0},
		{name: "zero", args: []string{"0"}, wantExit: true, wantStatus: 0},
		{name: "nonzero", args: []string{"42"}, wantExit: true, wantStatus: 42},
		{name: "maximum", args: []string{"255"}, wantExit: true, wantStatus: 255},
		{name: "negative", args: []string{"-1"}, wantStatus: statusUsageError, wantError: true},
		{name: "too large", args: []string{"256"}, wantStatus: statusUsageError, wantError: true},
		{name: "not a number", args: []string{"nope"}, wantStatus: statusUsageError, wantError: true},
		{name: "too many", args: []string{"1", "2"}, wantStatus: statusUsageError, wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotExit, gotStatus, err := parseExit(test.args)
			if gotExit != test.wantExit || gotStatus != test.wantStatus || (err != nil) != test.wantError {
				t.Fatalf(
					"parseExit(%#v) = (%v, %d, %v), want (%v, %d, error=%v)",
					test.args, gotExit, gotStatus, err, test.wantExit, test.wantStatus, test.wantError,
				)
			}
		})
	}
}

func TestChangeDirectory(t *testing.T) {
	t.Run("explicit path including spaces", func(t *testing.T) {
		sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
		var changedTo string
		sh.chdir = func(path string) error {
			changedTo = path
			return nil
		}

		status, err := sh.changeDirectory([]string{`C:\Program Files`})
		if err != nil || status != statusOK {
			t.Fatalf("changeDirectory returned status %d and error %v", status, err)
		}
		if changedTo != `C:\Program Files` {
			t.Fatalf("changed directory to %q, want %q", changedTo, `C:\Program Files`)
		}
	})

	t.Run("home directory", func(t *testing.T) {
		sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
		sh.userHomeDir = func() (string, error) { return "test-home", nil }
		var changedTo string
		sh.chdir = func(path string) error {
			changedTo = path
			return nil
		}

		status, err := sh.changeDirectory(nil)
		if err != nil || status != statusOK || changedTo != "test-home" {
			t.Fatalf("changeDirectory(nil) = status %d, error %v, path %q", status, err, changedTo)
		}
	})

	t.Run("too many arguments", func(t *testing.T) {
		sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
		status, err := sh.changeDirectory([]string{"one", "two"})
		if status != statusUsageError || err == nil {
			t.Fatalf("changeDirectory returned status %d and error %v, want usage error", status, err)
		}
	})

	t.Run("home lookup error", func(t *testing.T) {
		sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
		sh.userHomeDir = func() (string, error) { return "", errors.New("home unavailable") }
		status, err := sh.changeDirectory(nil)
		if status != statusGeneralError || err == nil || !strings.Contains(err.Error(), "home unavailable") {
			t.Fatalf("changeDirectory returned status %d and error %v, want home lookup error", status, err)
		}
	})

	t.Run("chdir error", func(t *testing.T) {
		sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
		sh.chdir = func(string) error { return errors.New("permission denied") }
		status, err := sh.changeDirectory([]string{"elsewhere"})
		if status != statusGeneralError || err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("changeDirectory returned status %d and error %v, want chdir error", status, err)
		}
	})
}

func TestShellStopsAfterFirstEOF(t *testing.T) {
	input := &singleEOFReader{}
	var stdout, stderr bytes.Buffer
	status := newShell(input, &stdout, &stderr, false).run()

	if status != statusOK {
		t.Fatalf("run returned %d, want %d", status, statusOK)
	}
	if input.reads != 1 {
		t.Fatalf("shell read from an exhausted input %d times, want exactly once", input.reads)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("empty input produced stdout %q and stderr %q", stdout.String(), stderr.String())
	}
}

func TestShellHandlesCRLFAndExitStatus(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := newShell(strings.NewReader("\r\n  \t\r\nexit 23\r\n"), &stdout, &stderr, false).run()

	if status != 23 {
		t.Fatalf("run returned %d, want 23", status)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("run produced stdout %q and stderr %q", stdout.String(), stderr.String())
	}
}

func TestInvalidExitDoesNotStopShell(t *testing.T) {
	var stderr bytes.Buffer
	status := newShell(strings.NewReader("exit nope\nexit 7\n"), io.Discard, &stderr, false).run()

	if status != 7 {
		t.Fatalf("run returned %d, want 7", status)
	}
	if !strings.Contains(stderr.String(), "status must be an integer") {
		t.Fatalf("stderr = %q, want invalid status message", stderr.String())
	}
}

func TestShellReportsParseErrorAndContinues(t *testing.T) {
	var stderr bytes.Buffer
	status := newShell(strings.NewReader("command 'unfinished\nexit 9\n"), io.Discard, &stderr, false).run()

	if status != 9 {
		t.Fatalf("run returned %d, want 9", status)
	}
	if !strings.Contains(stderr.String(), "parse command: unterminated") {
		t.Fatalf("stderr = %q, want parse error", stderr.String())
	}
}

func TestShellReportsReadError(t *testing.T) {
	wantErr := errors.New("device failed")
	var stderr bytes.Buffer
	status := newShell(errorReader{err: wantErr}, io.Discard, &stderr, false).run()

	if status != statusGeneralError {
		t.Fatalf("run returned %d, want %d", status, statusGeneralError)
	}
	if !strings.Contains(stderr.String(), wantErr.Error()) {
		t.Fatalf("stderr = %q, want read error %q", stderr.String(), wantErr)
	}
}

func TestShellPrompt(t *testing.T) {
	t.Run("current directory", func(t *testing.T) {
		var stdout bytes.Buffer
		sh := newShell(strings.NewReader("exit\n"), &stdout, io.Discard, true)
		sh.getwd = func() (string, error) { return filepath.Join("root", "workspace"), nil }

		if status := sh.run(); status != statusOK {
			t.Fatalf("run returned %d", status)
		}
		if got, want := stdout.String(), "workspace > "; got != want {
			t.Fatalf("prompt = %q, want %q", got, want)
		}
	})

	t.Run("working directory error", func(t *testing.T) {
		var stdout bytes.Buffer
		sh := newShell(strings.NewReader("exit\n"), &stdout, io.Discard, true)
		sh.getwd = func() (string, error) { return "", errors.New("unavailable") }

		if status := sh.run(); status != statusOK {
			t.Fatalf("run returned %d", status)
		}
		if got, want := stdout.String(), "> "; got != want {
			t.Fatalf("fallback prompt = %q, want %q", got, want)
		}
	})
}

func TestExternalCommandReceivesParsedArguments(t *testing.T) {
	enableHelperProcess(t)
	line := helperCommandLine("args", "alpha", "two words", "", `C:\Program Files\tool.exe`)
	var stdout, stderr bytes.Buffer
	status := newShell(strings.NewReader(line), &stdout, &stderr, false).run()

	if status != statusOK {
		t.Fatalf("run returned %d; stderr = %q", status, stderr.String())
	}

	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decode helper output %q: %v", stdout.String(), err)
	}
	want := []string{"alpha", "two words", "", `C:\Program Files\tool.exe`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("external command received %#v, want %#v", got, want)
	}
}

func TestExternalCommandReceivesShellStdin(t *testing.T) {
	enableHelperProcess(t)
	line := helperCommandLine("stdin")
	payload := "first line\r\nsecond line\n"
	var stdout, stderr bytes.Buffer
	status := newShell(strings.NewReader(line+"\r\n"+payload), &stdout, &stderr, false).run()

	if status != statusOK {
		t.Fatalf("run returned %d; stderr = %q", status, stderr.String())
	}
	if got := stdout.String(); got != payload {
		t.Fatalf("child stdin was echoed as %q, want %q", got, payload)
	}
}

func TestExternalCommandStreamsOutputAndError(t *testing.T) {
	enableHelperProcess(t)
	line := helperCommandLine("streams")
	var stdout, stderr bytes.Buffer
	status := newShell(strings.NewReader(line), &stdout, &stderr, false).run()

	if status != statusOK {
		t.Fatalf("run returned %d; stderr = %q", status, stderr.String())
	}
	if stdout.String() != "helper stdout" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.String() != "helper stderr" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestExternalCommandExitStatusIsPreserved(t *testing.T) {
	enableHelperProcess(t)
	line := helperCommandLine("exit", "17")
	var stderr bytes.Buffer
	status := newShell(strings.NewReader(line), io.Discard, &stderr, false).run()

	if status != 17 {
		t.Fatalf("run returned %d, want 17", status)
	}
	if !strings.Contains(stderr.String(), "exit status 17") {
		t.Fatalf("stderr = %q, want child exit status", stderr.String())
	}
}

func TestCommandNotFound(t *testing.T) {
	sh := newShell(strings.NewReader(""), io.Discard, io.Discard, false)
	exit, status, err := sh.executeLine("go-shell-command-that-does-not-exist-7b73ed")

	if exit || status != statusCommandNotFound || err == nil {
		t.Fatalf("executeLine returned (%v, %d, %v), want command-not-found error", exit, status, err)
	}
	if !strings.Contains(err.Error(), "command not found") {
		t.Fatalf("error = %q, want command-not-found message", err)
	}
}

func TestNonTerminalFileIsNotInteractive(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "go-shell-input-*")
	if err != nil {
		t.Fatalf("create temporary input: %v", err)
	}
	defer file.Close()

	if isInteractive(file) {
		t.Fatal("a regular file was reported as an interactive terminal")
	}
}

// TestHelperProcess runs this test binary as a controlled child process. It is
// invoked only by tests that set GO_SHELL_HELPER_PROCESS.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_SHELL_HELPER_PROCESS") != "1" {
		return
	}

	separator := -1
	for index, arg := range os.Args {
		if arg == "--" {
			separator = index
			break
		}
	}
	if separator == -1 || separator+1 >= len(os.Args) {
		fmt.Fprint(os.Stderr, "helper mode missing")
		os.Exit(98)
	}

	mode := os.Args[separator+1]
	args := os.Args[separator+2:]
	switch mode {
	case "args":
		if err := json.NewEncoder(os.Stdout).Encode(args); err != nil {
			os.Exit(97)
		}
	case "stdin":
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			os.Exit(96)
		}
	case "streams":
		fmt.Fprint(os.Stdout, "helper stdout")
		fmt.Fprint(os.Stderr, "helper stderr")
	case "exit":
		if len(args) != 1 {
			os.Exit(95)
		}
		code, err := strconv.Atoi(args[0])
		if err != nil {
			os.Exit(94)
		}
		os.Exit(code)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q", mode)
		os.Exit(93)
	}

	os.Exit(0)
}

type singleEOFReader struct {
	reads int
}

func (r *singleEOFReader) Read([]byte) (int, error) {
	r.reads++
	if r.reads > 1 {
		panic("read after EOF")
	}
	return 0, io.EOF
}

type errorReader struct {
	err error
}

type emptyReader struct {
	reads int
}

func (r *emptyReader) Read([]byte) (int, error) {
	r.reads++
	return 0, nil
}

func (r errorReader) Read([]byte) (int, error) {
	return 0, r.err
}

func enableHelperProcess(t *testing.T) {
	t.Helper()
	t.Setenv("GO_SHELL_HELPER_PROCESS", "1")
}

func helperCommandLine(mode string, args ...string) string {
	parts := []string{
		quoteArgument(os.Args[0]),
		"-test.run=^TestHelperProcess$",
		"--",
		quoteArgument(mode),
	}
	for _, arg := range args {
		parts = append(parts, quoteArgument(arg))
	}
	return strings.Join(parts, " ")
}

func quoteArgument(arg string) string {
	return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
}

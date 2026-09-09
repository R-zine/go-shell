package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const (
	statusOK              = 0
	statusGeneralError    = 1
	statusUsageError      = 2
	statusCommandNotFound = 127
)

type shell struct {
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
	interactive bool
	getwd       func() (string, error)
	chdir       func(string) error
	userHomeDir func() (string, error)
}

func newShell(stdin io.Reader, stdout, stderr io.Writer, interactive bool) *shell {
	return &shell{
		stdin:       stdin,
		stdout:      stdout,
		stderr:      stderr,
		interactive: interactive,
		getwd:       os.Getwd,
		chdir:       os.Chdir,
		userHomeDir: os.UserHomeDir,
	}
}

// run reads and executes commands until exit is requested or the input ends.
// Its return value is suitable for passing to os.Exit.
func (s *shell) run() int {
	lastStatus := statusOK

	for {
		if s.interactive {
			s.printPrompt()
		}

		line, readErr := readLine(s.stdin)
		line = trimLineEnding(line)

		if line != "" {
			exit, status, err := s.executeLine(line)
			lastStatus = status
			if err != nil {
				fmt.Fprintln(s.stderr, err)
			}
			if exit {
				return status
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return lastStatus
			}

			fmt.Fprintf(s.stderr, "read input: %v\n", readErr)
			return statusGeneralError
		}
	}
}

func (s *shell) printPrompt() {
	cwd, err := s.getwd()
	if err != nil {
		fmt.Fprint(s.stdout, "> ")
		return
	}

	fmt.Fprintf(s.stdout, "%s > ", filepath.Base(cwd))
}

func (s *shell) executeLine(line string) (exit bool, status int, err error) {
	args, err := parseArgs(line)
	if err != nil {
		return false, statusUsageError, fmt.Errorf("parse command: %w", err)
	}
	if len(args) == 0 {
		return false, statusOK, nil
	}

	switch args[0] {
	case "cd":
		status, err := s.changeDirectory(args[1:])
		return false, status, err
	case "exit":
		return parseExit(args[1:])
	default:
		status, err := s.runExternal(args)
		return false, status, err
	}
}

func (s *shell) changeDirectory(args []string) (int, error) {
	if len(args) > 1 {
		return statusUsageError, errors.New("cd: too many arguments")
	}

	var path string
	if len(args) == 0 {
		home, err := s.userHomeDir()
		if err != nil {
			return statusGeneralError, fmt.Errorf("cd: determine home directory: %w", err)
		}
		path = home
	} else {
		path = args[0]
	}

	if err := s.chdir(path); err != nil {
		return statusGeneralError, fmt.Errorf("cd %q: %w", path, err)
	}

	return statusOK, nil
}

func parseExit(args []string) (exit bool, status int, err error) {
	if len(args) > 1 {
		return false, statusUsageError, errors.New("exit: too many arguments")
	}
	if len(args) == 0 {
		return true, statusOK, nil
	}

	code, parseErr := strconv.Atoi(args[0])
	if parseErr != nil || code < 0 || code > 255 {
		return false, statusUsageError, fmt.Errorf("exit: status must be an integer from 0 to 255: %q", args[0])
	}

	return true, code, nil
}

func (s *shell) runExternal(args []string) (int, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = s.stdin
	cmd.Stdout = s.stdout
	cmd.Stderr = s.stderr

	err := cmd.Run()
	if err == nil {
		return statusOK, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), fmt.Errorf("%s: %w", args[0], err)
	}

	if errors.Is(err, exec.ErrNotFound) {
		return statusCommandNotFound, fmt.Errorf("%s: command not found", args[0])
	}

	return statusGeneralError, fmt.Errorf("%s: %w", args[0], err)
}

// parseArgs tokenizes a command line without invoking an operating-system shell.
// Whitespace separates arguments, single and double quotes preserve whitespace,
// and a backslash can escape whitespace or a quote. Other backslashes are
// preserved so unquoted Windows paths continue to work.
func parseArgs(line string) ([]string, error) {
	runes := []rune(line)
	args := make([]string, 0)
	var current strings.Builder
	var quote rune
	tokenStarted := false

	appendCurrent := func() {
		args = append(args, current.String())
		current.Reset()
		tokenStarted = false
	}

	for index := 0; index < len(runes); index++ {
		char := runes[index]

		if quote != 0 {
			if char == quote {
				quote = 0
				continue
			}

			if quote == '"' && char == '\\' && index+1 < len(runes) {
				next := runes[index+1]
				if next == '"' {
					current.WriteRune(next)
					index++
					continue
				}
			}

			current.WriteRune(char)
			continue
		}

		switch {
		case unicode.IsSpace(char):
			if tokenStarted {
				appendCurrent()
			}
		case char == '\'' || char == '"':
			quote = char
			tokenStarted = true
		case char == '\\' && index+1 < len(runes):
			next := runes[index+1]
			if unicode.IsSpace(next) || next == '\'' || next == '"' {
				current.WriteRune(next)
				tokenStarted = true
				index++
				continue
			}
			current.WriteRune(char)
			tokenStarted = true
		default:
			current.WriteRune(char)
			tokenStarted = true
		}
	}

	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	if tokenStarted {
		appendCurrent()
	}

	return args, nil
}

func trimLineEnding(line string) string {
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r")
}

// readLine deliberately avoids buffering past the newline. The same input is
// handed to child processes, so reading ahead here would hide input from them.
func readLine(input io.Reader) (string, error) {
	const maxConsecutiveEmptyReads = 100

	var line strings.Builder
	var buffer [1]byte
	emptyReads := 0

	for {
		bytesRead, err := input.Read(buffer[:])
		if bytesRead > 0 {
			emptyReads = 0
			line.WriteByte(buffer[0])
			if buffer[0] == '\n' {
				return line.String(), err
			}
		} else if err == nil {
			emptyReads++
			if emptyReads >= maxConsecutiveEmptyReads {
				return line.String(), io.ErrNoProgress
			}
		}

		if err != nil {
			return line.String(), err
		}
	}
}

func isInteractive(input *os.File) bool {
	info, err := input.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func main() {
	os.Exit(newShell(os.Stdin, os.Stdout, os.Stderr, isInteractive(os.Stdin)).run())
}

# Go Shell

Go Shell is a small, cross-platform command runner written with the Go standard
library. It executes programs directly and provides `cd` and `exit` as built-in
commands.

## Features

- Handles Unix (`LF`) and Windows (`CRLF`) terminal input.
- Exits cleanly when standard input reaches EOF.
- Supports repeated whitespace, tabs, single-quoted arguments, double-quoted
  arguments, empty quoted arguments, and escaped spaces or quotes.
- Connects child processes to the shell's standard input, output, and error
  streams.
- Supports `cd [path]`; without a path, `cd` uses the current user's home
  directory.
- Supports `exit [status]`, where the optional status is from 0 through 255.

## Scope

Commands are executed directly rather than through `sh`, PowerShell, or
`cmd.exe`. Consequently, this project intentionally does not interpret shell
operators such as pipelines and redirects, expand environment variables or
wildcards, or provide job control. Platform-shell features can still be used by
explicitly running that shell, for example `cmd /C "dir"` on Windows or
`sh -c "printf 'hello\n' | grep hello"` on Unix.

## Run

Go 1.22 or newer is required.

```console
go run .
```

## Test

```console
go test ./...
go vet ./...
```

## Pre-commit hook

Enable the repository's pre-commit hook once after cloning:

```console
git config core.hooksPath .githooks
```

Before every commit, the hook rejects unformatted Go files and runs `go vet
./...` followed by `go test ./...`.

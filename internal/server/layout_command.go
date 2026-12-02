package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// restoredCommandLine builds the first input line for the interactive shell.
// Layouts store literal argv, including empty arguments and shell syntax.
func restoredCommandLine(shell string, argv []string) (line, script string, err error) {
	if cleanCommandArgv(argv) == nil {
		return "", "", errors.New("invalid saved command")
	}
	words := make([]string, len(argv))
	for i, arg := range argv {
		if strings.IndexByte(arg, 0) >= 0 {
			return "", "", errors.New("saved argument contains NUL")
		}
		words[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	command := strings.Join(words, " ")
	var suffix string
	switch filepath.Base(shell) {
	case "sh", "bash", "dash", "ash", "zsh", "ksh", "mksh", "pdksh", "yash":
		// Keep a saved executable called e.g. "exit" or "exec" from
		// being interpreted as an instruction to the owning shell.
		// A failed first job must also return to a prompt when a login
		// profile enables errexit. The AND list preserves its exit status.
		suffix = " && :"
		line := "( " + command + " )" + suffix
		// Before the prompt is ready the PTY may still be canonical.
		// POSIX guarantees room for a 255-byte line including its newline.
		if len(line) < 255 && strings.IndexFunc(line, unicode.IsControl) == -1 {
			return line, "", nil
		}
	}

	// Terminal line editors interpret control bytes, and the input buffer
	// can truncate long lines. Other shells have different quoting
	// rules. In these cases submit only a short, literal launcher and pass
	// argv in a private script. The fixed /tmp prefix keeps this pathname
	// free of shell syntax even when the user's TMPDIR contains it.
	f, err := os.CreateTemp("/tmp", "qmm-command-*")
	if err != nil {
		return "", "", err
	}
	path := f.Name()
	_, err = f.WriteString("exec " + command + "\n")
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", "", err
	}
	return "/bin/sh " + path + suffix, path, nil
}

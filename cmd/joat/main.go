// Command joat is the JoAT version control CLI.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/priyanshupathak32/joat/internal/store"
)

const usage = `usage:
  joat hash-object [-w] <file>   print the object ID of a file; -w also stores it in ./.joat
  joat cat-file <id>             print the content of a stored object`

// repoDir is where the repository lives until "joat init" exists (story M001-A).
const repoDir = ".joat"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "joat:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	switch args[0] {
	case "hash-object":
		return hashObject(args[1:], stdout)
	case "cat-file":
		return catFile(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

func hashObject(args []string, stdout io.Writer) error {
	write := false
	if len(args) > 0 && args[0] == "-w" {
		write = true
		args = args[1:]
	}
	if len(args) != 1 {
		return fmt.Errorf("%s", usage)
	}
	content, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	if !write {
		fmt.Fprintln(stdout, store.HashBlob(content))
		return nil
	}
	id, err := store.WriteBlob(repoDir, content)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, id)
	return nil
}

func catFile(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("%s", usage)
	}
	content, err := store.ReadBlob(repoDir, args[0])
	if err != nil {
		return err
	}
	_, err = stdout.Write(content)
	return err
}

// Command joat is the JoAT version control CLI.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/store"
)

const usage = `usage:
  joat init [dir]                create a repository in dir (default: current directory)
  joat add <path>...             stage files and folders (run from the repository root)
  joat hash-object [-w] <file>   print the object ID of a file; -w also stores it in the repository
  joat cat-file <id>             print the content of a stored object`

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
	case "init":
		return initRepo(args[1:], stdout)
	case "add":
		return add(args[1:], stdout)
	case "hash-object":
		return hashObject(args[1:], stdout)
	case "cat-file":
		return catFile(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

func initRepo(args []string, stdout io.Writer) error {
	dir := "."
	if len(args) > 1 {
		return fmt.Errorf("%s", usage)
	}
	if len(args) == 1 {
		dir = args[0]
		if dir == "" || strings.HasPrefix(dir, "-") {
			return fmt.Errorf("invalid directory %q\n%s", dir, usage)
		}
	}
	root, err := repo.Init(dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Initialised empty joat repository in %s\n", root)
	return nil
}

func add(args []string, stdout io.Writer) error {
	res, err := stage.Add(".", args)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "staged %d new, %d modified, %d unchanged", res.New, res.Modified, res.Unchanged)
	if res.Replaced > 0 {
		fmt.Fprintf(stdout, ", %d replaced (file/folder change)", res.Replaced)
	}
	fmt.Fprintln(stdout)
	return nil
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
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	id, err := store.WriteBlob(root, content)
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
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	content, err := store.ReadBlob(root, args[0])
	if err != nil {
		return err
	}
	_, err = stdout.Write(content)
	return err
}

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// openLimit is above what any dialog here takes, so a file that is too large
// is refused with its own message instead of being read whole.
const openLimit = 16 << 20

// openText asks for a YAML file and reads it. name is empty when the user
// closed the dialog.
func openText() (name, text string, err error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "Import YAML file",
		Filters: []mygo.FileFilter{{Name: "YAML", Extensions: []string{"yaml", "yml"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", "", err
	}
	name = filepath.Base(paths[0])
	info, err := os.Stat(paths[0])
	if err != nil {
		return name, "", err
	}
	if info.Size() > openLimit {
		return name, "", fmt.Errorf("%s is too large to import", name)
	}
	data, err := os.ReadFile(paths[0])
	return name, string(data), err
}

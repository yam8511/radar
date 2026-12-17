package main

import (
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/skyhook-io/radar/internal/server"
)

// pickFile asks for one local file. The path is empty when the user closed
// the dialog.
func pickFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Upload file"})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// saveStream asks where a file from a Pod goes and writes it there.
func saveStream(name string, r io.Reader) (string, error) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{DefaultPath: filepath.Base(name)})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", server.ErrSaveCancelled
	}
	return path, writeStream(path, r)
}

// writeStream writes beside path first: a transfer that breaks off leaves
// neither half a file nor a file it was to replace gone.
func writeStream(path string, r io.Reader) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".radar-*.partial")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, r); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

package webdocs

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var (
	hubVersion = regexp.MustCompile(`ARIZUKO_VERSION = '(v[0-9.]+)'`)
	packageRef = regexp.MustCompile(`kronael/arizuko/packages/[a-z-]+@(v[0-9.]*[0-9])`)
)

// TestPackageRefsNameTheDocumentedRelease: a page ships with its release, so a
// package it tells the reader to install is that release's.
func TestPackageRefsNameTheDocumentedRelease(t *testing.T) {
	root := filepath.Join("..", "..")
	pages := filepath.Join(root, "template/web/pub/arizuko")
	hub, err := os.ReadFile(filepath.Join(pages, "assets/hub.js"))
	if err != nil {
		t.Fatal(err)
	}
	version := hubVersion.FindSubmatch(hub)
	if version == nil {
		t.Fatal("assets/hub.js names no ARIZUKO_VERSION")
	}
	files := []string{filepath.Join(root, "README.md"), filepath.Join(root, "EXTENDING.md")}
	err = filepath.WalkDir(pages, func(path string, _ fs.DirEntry, err error) error {
		if filepath.Ext(path) == ".html" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range packageRef.FindAllSubmatch(text, -1) {
			seen++
			if string(ref[1]) != string(version[1]) {
				t.Errorf("%s installs %s, and the docs are of %s", file, ref[0], version[1])
			}
		}
	}
	if seen < 10 {
		t.Fatalf("found only %d package references", seen)
	}
}

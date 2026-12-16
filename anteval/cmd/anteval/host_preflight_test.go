package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

type fakeHost struct {
	missing         string
	images          []string
	imageError      bool
	availableImages map[string]bool
	meminfo         string
}

func (f *fakeHost) Stat(path string) (os.FileInfo, error) {
	if strings.HasPrefix(path, "/usr/bin/") {
		if path == f.missing {
			return nil, os.ErrNotExist
		}
		return os.Stat(".")
	}
	return os.Stat(path)
}
func (f *fakeHost) ReadFile(path string) ([]byte, error) {
	if path == "/proc/meminfo" {
		if f.meminfo != "" {
			return []byte(f.meminfo), nil
		}
		return []byte("MemAvailable: 999999999 kB\n"), nil
	}
	return os.ReadFile(path)
}
func (f *fakeHost) InspectImages(_ context.Context, images []string) error {
	f.images = images
	if f.imageError {
		return errors.New("image unavailable")
	}
	for _, image := range images {
		if f.availableImages != nil && !f.availableImages[image] {
			return fmt.Errorf("image unavailable: %s", image)
		}
	}
	return nil
}

func preflightFixture(t *testing.T) (lifecycleOptions, map[string]string) {
	t.Helper()
	opts := lifecycleFixture(t)
	cfg, err := godotenv.Read(opts.envFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg["HOST_APP_DIR"] = t.TempDir()
	dir := filepath.Join(cfg["HOST_APP_DIR"], "template", "services", "litellm")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "services:\n  litellm:\n    image: gateway:tag\n  litellm_db:\n    image: db:tag\n"
	if err := os.WriteFile(filepath.Join(dir, "litellm.yml"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := godotenv.Write(cfg, opts.envFile); err != nil {
		t.Fatal(err)
	}
	return opts, cfg
}

func TestPreflightRefusesBeforeCreation(t *testing.T) {
	for _, failure := range []string{"runsc", "gvisor-bin", "fragment", "fragment-invalid", "image"} {
		t.Run(failure, func(t *testing.T) {
			opts, cfg := preflightFixture(t)
			host := &fakeHost{}
			var path string
			switch failure {
			case "runsc", "gvisor-bin":
				host.missing = "/usr/bin/" + failure
			case "fragment", "fragment-invalid":
				path = filepath.Join(cfg["HOST_APP_DIR"], "template", "services", "litellm", "litellm.yml")
			case "image":
				host.imageError = true
			}
			if strings.HasSuffix(failure, "invalid") {
				if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if path != "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			cli := &fakeLifecycle{host: host}
			if err := doLifecycle(context.Background(), cli, opts); err == nil {
				t.Fatal("accepted missing prerequisite")
			}
			if len(cli.calls) != 0 {
				t.Fatalf("lifecycle actions: %v", cli.calls)
			}
			entries, err := os.ReadDir(os.Getenv("ARIZUKO_DATA_DIR"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("private directory created: %v, %v", entries, err)
			}
		})
	}
}

func TestPreflightChecksGatewayImages(t *testing.T) {
	_, cfg := preflightFixture(t)
	want := []string{"arizuko:latest", "arizuko-davd:latest", "arizuko-ant:latest", "gateway:tag", "db:tag"}
	host := &fakeHost{availableImages: map[string]bool{}}
	for _, image := range want {
		host.availableImages[image] = true
	}
	if err := preflight(context.Background(), host, cfg, true); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(host.images, want) {
		t.Fatalf("images = %v, want %v", host.images, want)
	}
}

// A direct run installs no gateway, so its preflight must not ask for the
// gateway images: a host that never cached them still runs it.
func TestPreflightSkipsGatewayImagesOnDirectRun(t *testing.T) {
	_, cfg := preflightFixture(t)
	host := &fakeHost{availableImages: map[string]bool{"arizuko:latest": true, "arizuko-davd:latest": true, "arizuko-ant:latest": true}}
	if err := os.Remove(filepath.Join(cfg["HOST_APP_DIR"], "template", "services", "litellm", "litellm.yml")); err != nil {
		t.Fatal(err)
	}
	if err := preflight(context.Background(), host, cfg, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"arizuko:latest", "arizuko-davd:latest", "arizuko-ant:latest"}; !reflect.DeepEqual(host.images, want) {
		t.Fatalf("images = %v, want %v", host.images, want)
	}
}

func TestImageInspectCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docker")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\nprintf '%s' \"$IMAGE_IDS\"\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("ARGS_FILE", filepath.Join(dir, "args"))
	t.Setenv("IMAGE_IDS", "sha256:one\nsha256:two\n")
	images := []string{"one:tag", "two:tag"}
	if err := (realHost{}).InspectImages(context.Background(), images); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	if string(args) != "image\ninspect\n--format\n{{.Id}}\none:tag\ntwo:tag\n" {
		t.Fatalf("docker arguments: %q", args)
	}
	t.Setenv("IMAGE_IDS", "sha256:one\n")
	if err := (realHost{}).InspectImages(context.Background(), images); err == nil {
		t.Fatal("accepted incomplete image inventory")
	}
}

func TestPreflightMemory(t *testing.T) {
	_, cfg := preflightFixture(t)
	cfg["RUNED_GUEST_MEM"] = "3G"
	needed := servicesMemoryKiB + 3*1024*1024
	for _, tc := range []struct {
		name      string
		available int
		refuse    bool
	}{
		{"below", needed - 1, true}, {"equal", needed, false}, {"above", needed + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &fakeHost{meminfo: fmt.Sprintf("MemAvailable: %d kB\n", tc.available)}
			err := preflight(context.Background(), host, cfg, true)
			if tc.refuse {
				if err == nil {
					t.Fatal("accepted insufficient memory")
				}
				for _, number := range []int{tc.available, servicesMemoryKiB, 3 * 1024 * 1024} {
					if !strings.Contains(err.Error(), fmt.Sprint(number)) {
						t.Errorf("error %q lacks %d", err, number)
					}
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, value := range []string{"", "0", "bad", "99999999999999999999G"} {
		cfg["RUNED_GUEST_MEM"] = value
		if err := checkMemory(&fakeHost{}, cfg); err == nil {
			t.Errorf("accepted guest memory %q", value)
		}
	}
	cfg["RUNED_GUEST_MEM"] = "1M"
	for _, value := range []string{"MemTotal: 100 kB\n", "MemAvailable: bad kB\n", "MemAvailable: 3 MB\n"} {
		if err := checkMemory(&fakeHost{meminfo: value}, cfg); err == nil {
			t.Errorf("accepted meminfo %q", value)
		}
	}
}

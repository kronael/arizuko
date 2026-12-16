package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type preflightHost interface {
	Stat(string) (os.FileInfo, error)
	ReadFile(string) ([]byte, error)
	InspectImages(context.Context, []string) error
}

type realHost struct{}

func (realHost) Stat(path string) (os.FileInfo, error) { return os.Stat(path) }
func (realHost) ReadFile(path string) ([]byte, error)  { return os.ReadFile(path) }
func (realHost) InspectImages(ctx context.Context, images []string) error {
	args := append([]string{"image", "inspect", "--format", "{{.Id}}"}, images...)
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return fmt.Errorf("docker image inspect: %w", err)
	}
	if len(strings.Fields(string(out))) != len(images) {
		return errors.New("docker image inspect returned incomplete results")
	}
	return nil
}
func (realCLI) Preflight(ctx context.Context, cfg map[string]string, isGateway bool) error {
	return preflight(ctx, realHost{}, cfg, isGateway)
}

// Measured 2026-11-08: krons daemon containers 291 MiB, an idle litellm
// gateway 610 MiB and its PostgreSQL about 80 MiB. The total times 1.5 rounds
// up to 1536 MiB.
const servicesMemoryKiB = 1536 * 1024

func checkMemory(host preflightHost, cfg map[string]string) error {
	mem := strings.TrimSpace(cfg["RUNED_GUEST_MEM"])
	factor := uint64(1024)
	if strings.HasSuffix(mem, "G") || strings.HasSuffix(mem, "g") {
		factor *= 1024
		mem = mem[:len(mem)-1]
	} else if strings.HasSuffix(mem, "M") || strings.HasSuffix(mem, "m") {
		mem = mem[:len(mem)-1]
	}
	guest, err := strconv.ParseUint(mem, 10, 64)
	if err != nil || guest == 0 || guest > (^uint64(0)-servicesMemoryKiB)/factor {
		return fmt.Errorf("invalid RUNED_GUEST_MEM %q", cfg["RUNED_GUEST_MEM"])
	}
	guest *= factor
	data, err := host.ReadFile("/proc/meminfo")
	if err != nil {
		return fmt.Errorf("read /proc/meminfo: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "MemAvailable:" {
			if len(fields) != 3 || fields[2] != "kB" {
				return errors.New("invalid MemAvailable in /proc/meminfo")
			}
			available, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return errors.New("invalid MemAvailable in /proc/meminfo")
			}
			if available < servicesMemoryKiB+guest {
				return fmt.Errorf("insufficient memory: available %d KiB, services and gateway %d KiB, sandbox %d KiB", available, servicesMemoryKiB, guest)
			}
			return nil
		}
	}
	return errors.New("missing MemAvailable in /proc/meminfo")
}

func preflight(ctx context.Context, host preflightHost, cfg map[string]string, isGateway bool) error {
	if err := checkMemory(host, cfg); err != nil {
		return err
	}
	for _, name := range []string{"runsc", "gvisor-bin"} {
		path := filepath.Join("/usr/bin", name)
		if _, err := host.Stat(path); err != nil {
			return fmt.Errorf("gVisor binary %s: %w", path, err)
		}
	}
	images := []string{"arizuko:latest", "arizuko-davd:latest", "arizuko-ant:latest"}
	if isGateway {
		gateway, err := gatewayImages(host, cfg["HOST_APP_DIR"])
		if err != nil {
			return err
		}
		images = append(images, gateway...)
	}
	if err := host.InspectImages(ctx, images); err != nil {
		return err
	}
	return nil
}

func gatewayImages(host preflightHost, appDir string) ([]string, error) {
	path := filepath.Join(appDir, "template", "services", "litellm", "litellm.yml")
	data, err := host.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var fragment struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &fragment); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var images []string
	for _, name := range []string{"litellm", "litellm_db"} {
		image := fragment.Services[name].Image
		if image == "" || strings.ContainsAny(image, "$ \t\r\n") {
			return nil, fmt.Errorf("invalid %s image in %s", name, path)
		}
		images = append(images, image)
	}
	return images, nil
}

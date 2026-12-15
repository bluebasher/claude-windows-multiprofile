// Command build compiles both executables into dist\:
//
//	go run ./tools/build            # version from `git describe`, else "dev"
//	go run ./tools/build -version v1.2.3 -arch arm64
//
// claude-profiles.exe is the console build; claude-profilesw.exe is the
// windowless build (GUI subsystem) that the tray, shortcuts and claude://
// links run.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	version := flag.String("version", "", "version to stamp (default: git describe)")
	arch := flag.String("arch", "amd64", "GOARCH: amd64 or arm64")
	out := flag.String("out", "dist", "output folder")
	flag.Parse()

	if *version == "" {
		*version = "dev"
		if b, err := exec.Command("git", "describe", "--tags", "--always", "--dirty").Output(); err == nil {
			*version = strings.TrimSpace(string(b))
		}
	}
	builds := []struct{ exe, ldflags string }{
		{"claude-profiles.exe", fmt.Sprintf("-s -w -X main.version=%s", *version)},
		{"claude-profilesw.exe", fmt.Sprintf("-s -w -H windowsgui -X main.gui=true -X main.version=%s", *version)},
	}
	for _, b := range builds {
		dst := filepath.Join(*out, b.exe)
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags", b.ldflags, "-o", dst, "./cmd/claude-profiles")
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+*arch, "CGO_ENABLED=0")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "build failed:", b.exe, err)
			os.Exit(1)
		}
		fmt.Println("built", dst, *version)
	}
}

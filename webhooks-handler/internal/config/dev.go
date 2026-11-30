//go:build !production

package config

import (
	"bufio"
	"log/slog"
	"os"
	"strings"
)

func init() {
	slog.Info("Running in DEV mode. Loading .env file")
	f, err := os.Open(".env")
	if err != nil {
		slog.Warn("dev: error reading .env", "error", err)
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		os.Setenv(k, v)
	}
	if err := sc.Err(); err != nil {
		slog.Warn("dev: error reading .env", "error", err)
	}
}

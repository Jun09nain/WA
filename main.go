package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/antigravity/whatsapp-arch/internal/ui"
)

const appID = "id.antigravity.WhatsAppArch"

func main() {
	dataDir, err := getDataDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gagal menentukan direktori data: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "gagal membuat direktori data %s: %v\n", dataDir, err)
		os.Exit(1)
	}

	app, err := ui.NewApp(appID, dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gagal inisialisasi aplikasi: %v\n", err)
		os.Exit(1)
	}

	os.Exit(app.Run(os.Args))
}

func getDataDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "whatsapp-arch"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "whatsapp-arch"), nil
}

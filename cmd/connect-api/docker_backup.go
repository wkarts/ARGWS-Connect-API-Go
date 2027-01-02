package main

import (
	"connect-api-go/internal/connect"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func dockerBackupStoreCommand() error {
	dir := os.Getenv("DATA_DIR")
	if !filepath.IsAbs(dir) {
		return errors.New("Docker backup requires absolute DATA_DIR")
	}
	unlock, err := acquireDataDirectory(dir)
	if err != nil {
		return err
	}
	defer unlock()
	result, err := connect.VerifyDockerBackupStore(dir)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"

	"dalibre/internal/calibre"
)

func librarySnapshot(args []string, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var info calibre.OfflineBackup
	var err error
	switch {
	case len(args) == 3 && args[0] == "create":
		info, err = calibre.BackupOffline(ctx, args[1], args[2])
	case len(args) == 2 && args[0] == "verify":
		info, err = calibre.VerifyOfflineBackup(ctx, args[1])
	case len(args) == 3 && args[0] == "restore":
		info, err = calibre.RestoreOffline(ctx, args[1], args[2])
	default:
		return errors.New("usage: library-snapshot create LIBRARY NEW_BACKUP | verify BACKUP | restore BACKUP NEW_LIBRARY")
	}
	if err != nil {
		return err
	}
	// A GUI subsystem process may have no console, but its exit status
	// must still reflect whether the snapshot was successfully published.
	_ = json.NewEncoder(out).Encode(info)
	return nil
}

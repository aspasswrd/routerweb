package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type deviceStore interface {
	list(context.Context) ([]Device, error)
	save(context.Context, Device) error
}

type jsonStore struct {
	mu      sync.Mutex
	path    string
	devices []Device
}

func openJSONStore() (*jsonStore, error) {
	dataFile := os.Getenv("DATA_FILE")
	if dataFile == "" {
		dataFile = "data/devices.json"
	}
	if err := os.MkdirAll(filepath.Dir(dataFile), 0755); err != nil {
		return nil, err
	}

	devices := []Device{}
	data, err := os.ReadFile(dataFile)
	if err == nil {
		if err := json.Unmarshal(data, &devices); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return &jsonStore{path: dataFile, devices: devices}, nil
}

func (store *jsonStore) list(context.Context) ([]Device, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]Device{}, store.devices...), nil
}

func (store *jsonStore) save(_ context.Context, device Device) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	next := append([]Device{}, store.devices...)
	found := false
	for i := range next {
		if next[i].MAC == device.MAC {
			next[i] = device
			found = true
			break
		}
	}
	if !found {
		next = append(next, device)
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = os.WriteFile(store.path+".tmp", data, 0644)
	}
	if err == nil {
		err = os.Rename(store.path+".tmp", store.path)
	}
	if err != nil {
		return err
	}
	store.devices = next
	return nil
}

type postgresStore struct {
	db *sql.DB
}

func (store *postgresStore) list(ctx context.Context) ([]Device, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT name, mac, mode FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []Device
	for rows.Next() {
		var device Device
		if err := rows.Scan(&device.Name, &device.MAC, &device.Mode); err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

func (store *postgresStore) save(ctx context.Context, device Device) error {
	_, err := store.db.ExecContext(ctx, `
  INSERT INTO devices (name, mac, mode) VALUES ($1, $2, $3)
  ON CONFLICT (mac) DO UPDATE SET name = EXCLUDED.name, mode = EXCLUDED.mode
 `, device.Name, device.MAC, device.Mode)
	return err
}

package app

import (
	"testing"
	"time"
)

func TestSystemFileSettings(t *testing.T) {
	cfg := &AppConfig{}
	a := &App{Infra: &Infra{config: cfg}}
	if a.SystemFileSyncLimit() != 50*1024*1024 {
		t.Fatal("size default")
	}
	interval, idle := a.SystemFileGCSettings()
	if interval != 24*time.Hour || idle != 90*24*time.Hour {
		t.Fatal(interval, idle)
	}
	cfg.App.SystemFileUnitMaxSize = 123
	cfg.App.SystemFileGCInterval = "2h"
	cfg.App.SystemFileBlobIdle = "48h"
	interval, idle = a.SystemFileGCSettings()
	if a.SystemFileSyncLimit() != 123 || interval != 2*time.Hour || idle != 48*time.Hour {
		t.Fatal("configured values")
	}
}

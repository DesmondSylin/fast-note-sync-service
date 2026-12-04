package app

import "time"

func (a *App) SystemFileSyncLimit() int64 {
	if a.config.App.SystemFileUnitMaxSize > 0 {
		return a.config.App.SystemFileUnitMaxSize
	}
	return 50 * 1024 * 1024
}
func (a *App) SystemFileGCSettings() (time.Duration, time.Duration) {
	interval, err := time.ParseDuration(a.config.App.SystemFileGCInterval)
	if err != nil || interval <= 0 {
		interval = 24 * time.Hour
	}
	idle, err := time.ParseDuration(a.config.App.SystemFileBlobIdle)
	if err != nil || idle <= 0 {
		idle = 90 * 24 * time.Hour
	}
	return interval, idle
}

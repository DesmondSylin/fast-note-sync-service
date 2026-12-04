package app

import (
	"context"
	"go.uber.org/zap"
	"time"
)

func (a *App) startSystemFileGC() {
	interval, idle := a.SystemFileGCSettings()
	ctx, cancel := context.WithCancel(context.Background())
	a.systemGCCancel = cancel
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		defer cancel()
		go func() {
			select {
			case <-a.shutdownCh:
				cancel()
			case <-ctx.Done():
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				users, err := a.UserRepo.GetAllUIDs(ctx)
				if err != nil {
					a.logger.Warn("system-file GC user query failed", zap.Error(err))
					continue
				}
				for _, uid := range users {
					if ctx.Err() != nil {
						return
					}
					if err := a.SystemFileService.CollectBlobs(ctx, uid, time.Now().Add(-idle)); err != nil {
						a.logger.Warn("system-file GC failed", zap.Int64("uid", uid), zap.Error(err))
					}
				}
			}
		}
	}()
}

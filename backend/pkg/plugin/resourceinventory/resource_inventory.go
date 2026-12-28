// Package resourceinventory sets up the background resource inventory of the host.
package resourceinventory

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/estatepolicy"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const inventoryDisabledMessage = "background resource inventory disabled"

func Configure(state *appstate.Service, ctrl resource.Controller, log logging.Logger) (func(context.Context) (func(), error), func()) {
	return startInventorySetup(func() (inventoryAttach, func()) {
		return openResourceInventory(state, ctrl, log)
	})
}

type inventoryAttach = func(context.Context) (func(), error)

// Setup runs once per host. Window attachment can retry without waiting for
// filesystem I/O; shutdown joins setup before the instance root is released.
func startInventorySetup(open func() (inventoryAttach, func())) (inventoryAttach, func()) {
	ready := make(chan struct{})
	var attach inventoryAttach
	var stop func()
	go func() {
		attach, stop = open()
		close(ready)
	}()
	attachWindow := func(ctx context.Context) (func(), error) {
		select {
		case <-ready:
			if attach == nil {
				return nil, resource.ErrInventoryDisabled
			}
			return attach(ctx)
		default:
			return nil, resource.ErrInventorySetupPending
		}
	}
	shutdown := sync.OnceFunc(func() {
		<-ready
		if stop != nil {
			stop()
		}
	})
	return attachWindow, shutdown
}

func openResourceInventory(state *appstate.Service, ctrl resource.Controller, log logging.Logger) (inventoryAttach, func()) {
	if err := state.CleanupEstateInventory(); err != nil {
		telemetryutil.LogError(context.Background(), log, logging.LevelWarn, inventoryDisabledMessage, err)
		return nil, nil
	}
	cfg, err := estatepolicy.Load(state.RootDir().FS(), os.Getenv("OMNIVIEW_DISABLE_ESTATE_INVENTORY") == "1")
	if err != nil {
		if !errors.Is(err, estatepolicy.ErrDisabled) {
			telemetryutil.LogError(context.Background(), log, logging.LevelWarn, inventoryDisabledMessage, err)
		}
		return nil, nil
	}
	file, remove, err := state.OpenEstateInventoryFile()
	if err == nil {
		if err = ctrl.ConfigureEstateSearch(file, cfg.Search); err != nil {
			err = errors.Join(err, remove())
		}
	}
	if err != nil {
		telemetryutil.LogError(context.Background(), log, logging.LevelWarn, inventoryDisabledMessage, err)
		return nil, nil
	}
	inventory := ctrl.ConfigureEstateInventory(cfg.Policy, cfg.Acquisition)
	stop := sync.OnceFunc(func() {
		if closeErr := errors.Join(ctrl.CloseEstateSearch(), remove()); closeErr != nil {
			telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "background resource inventory cleanup failed", closeErr)
		}
	})
	return inventory.Attach, stop
}

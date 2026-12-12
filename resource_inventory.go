package main

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/estatepolicy"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const inventoryDisabledMessage = "background resource inventory disabled"

func configureResourceInventory(state *appstate.Service, ctrl resource.Controller, log logging.Logger) (func(context.Context) (func(), error), func()) {
	if err := state.CleanupEstateInventory(); err != nil {
		log.Warnw(context.Background(), inventoryDisabledMessage, "error", err)
		return nil, nil
	}
	cfg, err := estatepolicy.Load(state.RootDir().FS(), os.Getenv("OMNIVIEW_DISABLE_ESTATE_INVENTORY") == "1")
	if err != nil {
		if !errors.Is(err, estatepolicy.ErrDisabled) {
			log.Warnw(context.Background(), inventoryDisabledMessage, "error", err)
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
		log.Warnw(context.Background(), inventoryDisabledMessage, "error", err)
		return nil, nil
	}
	inventory := ctrl.ConfigureEstateInventory(cfg.Policy, cfg.Acquisition)
	stop := sync.OnceFunc(func() {
		if closeErr := errors.Join(ctrl.CloseEstateSearch(), remove()); closeErr != nil {
			log.Warnw(context.Background(), "background resource inventory cleanup failed", "error", closeErr)
		}
	})
	return inventory.Attach, stop
}

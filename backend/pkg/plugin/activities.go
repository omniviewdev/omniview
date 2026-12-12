package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type activityProcess struct {
	generation string
	stop       func()
}

type activityBinding struct {
	mu        sync.Mutex
	service   *hostactivity.Service
	processes map[string]activityProcess
}

// ConfigureActivities connects process reporting and host-owned resource action observation.
func ConfigureActivities(manager Manager, controller resource.Controller, service *hostactivity.Service) {
	hub, ok := controller.(interface {
		SetRecorder(actions.Recorder)
		StartResourceAction(context.Context, sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error)
	})
	if !ok {
		panic("ConfigureActivities requires a resource action hub")
	}
	pm := manager.(*pluginManager)
	pm.activities = &activityBinding{
		service:   service,
		processes: make(map[string]activityProcess),
	}
	hub.SetRecorder(actions.NewRecorder(service, pm.reportActivityObservationError))
	service.SetActionStarter(hub.StartResourceAction)
}

func (pm *pluginManager) bindActivities(id string, backend plugintypes.PluginBackend) error {
	if pm.activities == nil {
		return nil
	}
	pm.retireActivities(id)

	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return err
	}
	client, ok := raw.(interface {
		ServeActivities(context.Context, sdkactivity.Reporter) (func(), error)
	})
	if !ok {
		return fmt.Errorf("plugin %s has invalid activity lifecycle provider", id)
	}

	generation := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stop, err := client.ServeActivities(ctx, pm.activities.service.Reporter(id, generation))
	if err != nil {
		retirementErr := pm.activities.service.RetireProducer(id, generation)
		if status.Code(err) == codes.Unimplemented {
			return retirementErr
		}
		return errors.Join(err, retirementErr)
	}

	pm.activities.mu.Lock()
	pm.activities.processes[id] = activityProcess{generation: generation, stop: stop}
	pm.activities.mu.Unlock()
	return nil
}

func (pm *pluginManager) retireActivities(id string) {
	if pm.activities == nil {
		return
	}
	pm.activities.mu.Lock()
	process, ok := pm.activities.processes[id]
	delete(pm.activities.processes, id)
	pm.activities.mu.Unlock()
	if ok {
		// Revoke producer ownership before stopping its callback server.
		_ = pm.activities.service.RetireProducer(id, process.generation)
		process.stop()
	}
}

// ActivityObservationError reports lost observation without claiming execution
// failed or inviting an automatic replay of an accepted mutation.
type ActivityObservationError struct {
	ID       string `json:"id"`
	PluginID string `json:"pluginID"`
	Message  string `json:"message"`
}

func (pm *pluginManager) reportActivityObservationError(pluginID, id string, err error, unavailable bool) {
	// Accepted execution continues. Never replay a mutation or claim rollback
	// because a presentation or storage update failed.
	pm.logger.Errorw(context.Background(), "activity observation could not be recorded",
		"pluginID", pluginID,
		"activityID", id,
		"error", sanitizeLogMessage(err.Error()),
	)
	if unavailable {
		pm.emitter.Emit("activity/observation-error", ActivityObservationError{
			ID:       id,
			PluginID: pluginID,
			Message:  "Activity updates could not be recorded. The remote action may still be running; do not retry it without checking its outcome.",
		})
	}
}

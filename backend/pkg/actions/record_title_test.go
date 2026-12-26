package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A record says what is done: its question asks whether to.
func TestABatchsRecordIsTitledByWhatIsDoneAndNotByItsQuestion(t *testing.T) {
	restart := resourcev2.ActionRequest{Action: "restart", ExpectedDescriptor: &sdkaction.Descriptor{Label: "Restart"}}
	remove := resourcev2.ActionRequest{Action: DeleteActionID}
	asked := func(title, kind string) access.Confirmation {
		return access.Confirmation{Title: title, Target: invocation.Target{ResourceType: "apps::v1::Deployment"}, Subject: &access.Subject{Kind: kind}}
	}
	require.Equal(t, "Restart 10 × Deployment", batchRecordTitle(asked("Restart (10 selected)?", "Deployment"), &restart, 10))
	require.Equal(t, "Delete 30 × Ingress", batchRecordTitle(asked("Delete 30 resources?", "Ingress"), &remove, 30))
	require.Equal(t, "Restart 2 objects", batchRecordTitle(asked("Restart (2 selected)?", "apps::v1::Deployment"), &restart, 2))
	require.Equal(t, "Delete Deployment web", batchRecordTitle(asked("Delete Deployment web?", "Deployment"), &remove, 1))
}

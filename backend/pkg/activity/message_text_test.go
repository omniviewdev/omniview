package activity

import (
	"encoding/json"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/auditgate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The audit gateway calls Subscribe, Attach and Snapshot, and is sent the events of activity/change/. What a plugin tells is free
// text that may hold a secret, so none of these has it, whoever asks. The app's own pages ask for it by calls of another name.
// A window whose first call for the texts failed asks again with the same subscription.
func TestASubscriptionGetsTheTextsOnceItAsksForThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFeedFrontend(t)
		heard := []string{}
		f.Feeds.broadcast = func(topic string, change Change) {
			heard = append(heard, topic+" "+change.Records[0].Presentation.Title)
		}
		_, page := newFeedWindow(1)
		sub, err := f.Subscribe(page)
		require.NoError(t, err)
		_, err = f.Attach(page, sub.ID)
		require.NoError(t, err)
		tell := func(title string) {
			_, publishErr := f.Service.Reporter("acme", "1").PublishMessage(t.Context(), messageSpec(title, ""))
			require.NoError(t, publishErr)
			time.Sleep(time.Second)
			synctest.Wait()
		}
		tell("first")
		whole, err := f.AttachWithText(page, sub.ID)
		require.NoError(t, err)
		require.Equal(t, "first", whole.Records[0].Presentation.Title)
		tell("second")
		require.Equal(t, []string{changeTopic(sub.ID) + " ", textTopic(sub.ID) + " second"}, heard)
	})
}

func TestWhatTheAuditGatewayReachesHasNoTextOfAMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const token = "made-up-token-5f3a"
		f := newFeedFrontend(t)
		heard := map[string][]byte{}
		var mu sync.Mutex // Each subscription is flushed by itself.
		f.Feeds.broadcast = func(topic string, change Change) {
			view := encodedView(t, change)
			mu.Lock()
			defer mu.Unlock()
			heard[topic] = append(heard[topic], view...)
		}
		_, gateway := newFeedWindow(1)
		_, page := newFeedWindow(2)
		reporter := f.Service.Reporter("acme", "1")
		tell := func(title string) {
			_, err := reporter.PublishMessage(t.Context(), sdk.Spec{Severity: severityError, Presentation: resourcev2.ActivityPresentation{Title: title + token, Message: token, Details: token}})
			require.NoError(t, err)
		}
		tell("before ")
		beginWork(t, f.Service, "Upgrade checkout")

		seen, err := f.Subscribe(gateway)
		require.NoError(t, err)
		attached, err := f.Attach(gateway, seen.ID)
		require.NoError(t, err)
		snapshot, err := f.Snapshot(gateway)
		require.NoError(t, err)
		own, err := f.SubscribeWithText(page)
		require.NoError(t, err)
		whole, err := f.AttachWithText(page, own.ID)
		require.NoError(t, err)
		again, err := f.SnapshotWithText(page)
		require.NoError(t, err)
		claim, err := f.PublishMessage(page, own.ID, `{"presentation":{"title":"x"},"severity":"error","source":{"pluginID":"claimed-by-a-page"}}`)
		require.NoError(t, err)
		require.NotEmpty(t, claim.ID)
		time.Sleep(time.Second) // Changes that come close together go out as one.
		// Where the gateway is not mapped, its calls run as a page's and may name that page's subscription.
		borrowed, err := f.Attach(page, own.ID)
		require.NoError(t, err)
		tell("after ")
		time.Sleep(time.Second)
		synctest.Wait()

		for name, answer := range map[string]any{"Subscribe": seen, "Attach": attached, "Snapshot": snapshot, "Attach of another": borrowed} {
			view := string(encodedView(t, answer))
			require.NotContains(t, view, token, name)
			require.NotContains(t, view, "claimed-by-a-page", "a page chooses it freely")
			for _, kept := range []string{"Upgrade checkout", `"kind":"message"`, `"severity":"error"`, `"pluginID":"acme"`} {
				require.Contains(t, view, kept, name)
			}
		}
		for name, answer := range map[string]any{"SubscribeWithText": own, "AttachWithText": whole, "SnapshotWithText": again} {
			require.Contains(t, string(encodedView(t, answer)), "before "+token, name)
		}
		require.NotEmpty(t, heard)
		policy, err := auditgate.Default()
		require.NoError(t, err)
		texts := 0
		for topic, data := range heard {
			if decision, _, _ := policy.ClassifyEvent(topic); decision == auditgate.Allow {
				require.NotContains(t, string(data), token, topic)
				require.Contains(t, string(data), `"kind":"message"`, topic)
				continue
			}
			require.Contains(t, string(data), "after "+token, topic)
			texts++
		}
		require.Equal(t, 1, texts, "the page is still sent the text")
		require.Len(t, heard, 2)
		for method, want := range map[string]auditgate.Decision{
			"Subscribe": auditgate.Allow, "Attach": auditgate.Allow, "Snapshot": auditgate.Allow,
			"SubscribeWithText": auditgate.Deny, "AttachWithText": auditgate.Deny, "SnapshotWithText": auditgate.Deny,
		} {
			rule, ok := policy.Method("github.com/omniviewdev/omniview/backend/pkg/activity.FrontendService." + method)
			require.True(t, ok, method)
			require.Equal(t, want, rule.Decision, method)
		}
	})
}

func encodedView(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return data
}

package sources

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// AlertsSource is the name of the source in the list.
const AlertsSource = "alerts"

const (
	// hostName is what a row of the host's own work is from.
	hostName = "Omniview"
	// noName is what a row of a plugin's page is from: the page names no plugin.
	noName       = "Unknown plugin"
	notConfirmed = "Not confirmed"
)

// AlertsConfig is what the alerts source needs.
type AlertsConfig struct {
	Registry Registry
	// Records are what the activity service holds.
	Records        func() []activity.Record
	PluginName     func(plugin string) string
	ConnectionName func(plugin, connection string) (string, bool)
}

// Alerts is the source of the alerts of plugins.
type Alerts struct {
	config AlertsConfig
	run    *runner
}

// NewAlerts reads the alerts now and after each Changed.
func NewAlerts(config AlertsConfig) *Alerts {
	a := &Alerts{config: config, run: newRunner()}
	a.run.serve(a.read)
	return a
}

// Changed says that an alert, or a name a row says, may be another. It does not block.
func (a *Alerts) Changed() { a.run.changed() }

// Close ends the source.
func (a *Alerts) Close() { a.run.close() }

func (a *Alerts) read(context.Context) {
	held := a.config.Records()
	cooling := map[string]bool{}
	var records []problems.Record
	for i := range held {
		record := &held[i]
		if record.Kind != "alert" || record.Alert == nil {
			continue
		}
		key := keyOf("alert", record.ID)
		// One that resolved cools down; one that is held no more is gone.
		if record.Alert.State == "resolved" {
			cooling[key] = true
			continue
		}
		records = append(records, a.row(key, record))
	}
	a.run.publish(a.config.Registry, sourceOf(AlertsSource), records, func(key string) (bool, bool) { return cooling[key], true })
}

// row is a firing alert in the alert's own words, or one that nothing confirms any more, as a warning that says so.
func (a *Alerts) row(key string, record *activity.Record) problems.Record {
	plugin, connection := record.Source.PluginID, record.Source.ConnectionID
	name, source := noName, problems.Subject{} //nolint:exhaustruct // Of nothing.
	if record.Via == activity.ViaHost {
		name = hostName
	}
	var target, unlisted string
	if plugin != "" {
		name = a.config.PluginName(plugin)
		source = problems.Subject{Kind: problems.SubjectPlugin, Plugin: plugin} //nolint:exhaustruct // Of a plugin.
		if known, ok := a.config.ConnectionName(plugin, connection); ok && connection != "" {
			target = known
			source = problems.Subject{Kind: problems.SubjectConnection, Plugin: plugin, Connection: connection} //nolint:exhaustruct // Of a connection.
		} else {
			unlisted = connection
		}
	}
	title, message := clean(record.Presentation.Title), clean(record.Presentation.Message)
	out := problems.Record{ //nolint:exhaustruct // An alert has no resource, check or evidence.
		Key: key, Subject: source, Severity: severity.Info, Label: title, Title: title,
		SourceName: name, TargetName: target, ConnectionName: target, Unlisted: unlisted,
	}
	// A snooze holds what the plugin wrote, and not that nothing confirms it any more, which is the host's word. One with
	// an end is held to severity and title, since a number in the message is no new alert; one with none, and the yes,
	// to the message too.
	brief := record.Severity + "\x00" + title
	whole := brief + "\x00" + message
	out.Tie = &problems.Tie{Timed: brief, Open: whole, Shown: whole}
	switch record.Severity {
	case "error":
		out.Severity = severity.Error
	case warningWord:
		out.Severity = severity.Warning
	}
	if message != "" {
		out.Title += ". " + message
	}
	if record.Alert.State != "firing" {
		out.Severity, out.Label = severity.Warning, notConfirmed
		out.Title = title + ". " + name + " is not reporting, so it is not known whether this is still true."
	}
	return out
}

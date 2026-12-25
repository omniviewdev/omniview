package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/state"
)

// The settings of a datasource and the one credential slot.
const (
	settingURL      = "url"
	settingKind     = "kind"
	settingUID      = "datasource_uid"
	settingUsername = "username"
	settingInsecure = "allow_insecure_http"

	// The kinds of a saved datasource, as the state file holds them. A product is a type of the form, and its kind is
	// the same word but for the cloud.
	kindGrafana    = "grafana"
	kindPrometheus = "prometheus"
	kindCloud      = "cloud"
	typeCloud      = "grafana_cloud"

	// Slot is the credential slot that a datasource binds its token to, under the datasource's id.
	Slot = "token"

	stateFile = "datasources.json"
	// maxStateBytes is the most of the state file, which holds no secret and what the SDK lists of datasources at most.
	maxStateBytes = 1 << 20
	stateMode     = 0o600
)

var (
	errSettings = errors.New("grafana: the settings of the datasource are not allowed")
	// errAddress is an address that no request is made to, and errPlain one that is plain HTTP without the opt-in.
	errAddress = fmt.Errorf("%w: the address", errSettings)
	errPlain   = fmt.Errorf("%w: plain HTTP without the opt-in", errAddress)
	errUnknown = errors.New("grafana: there is no datasource of that id")
	errSplit   = errors.New("grafana: the read does not fit one response")

	datasourceUID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	labelName     = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// datasource is one saved datasource. It holds no secret.
type datasource struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Slot     string            `json:"slot,omitempty"`
	Settings map[string]string `json:"settings"`
}

func (d datasource) value(name string) string { return d.Settings[name] }

func (d datasource) kind() string { return d.Settings[settingKind] }

// typeOf is the product of a saved kind, and empty for a word that is no kind.
func typeOf(kind string) string {
	switch kind {
	case kindGrafana, kindPrometheus:
		return kind
	case kindCloud:
		return typeCloud
	}
	return ""
}

// kindOf is the kind that a product is saved as, and empty for a word that is no product.
func kindOf(product string) string {
	if product == typeCloud {
		return kindCloud
	}
	return typeOf(product)
}

// fieldsOf are the names of the fields of a product, and nil for a word that is none.
func fieldsOf(product string) []string {
	for _, known := range form().Types {
		if known.ID != product {
			continue
		}
		out := make([]string, len(known.Fields))
		for i, field := range known.Fields {
			out[i] = field.Name
		}
		return out
	}
	return nil
}

// signals is the datasource as it is listed: its product, and the values of that product alone. What a state file holds of
// another product is not listed, and a save of what is listed leaves it out.
func (d datasource) signals() signals.Datasource {
	out := signals.Datasource{ID: d.ID, Name: d.Name, Values: nil, CredentialSlot: d.Slot, Type: typeOf(d.kind())}
	for _, name := range fieldsOf(out.Type) {
		if value := d.Settings[name]; value != "" {
			out.Values = append(out.Values, signals.SettingValue{Name: name, Value: value})
		}
	}
	return out
}

func datasourceOf(in signals.Datasource) datasource {
	out := datasource{ID: in.ID, Name: in.Name, Slot: in.CredentialSlot, Settings: make(map[string]string, len(in.Values)+1)}
	for _, value := range in.Values {
		if value.Value != "" {
			out.Settings[value.Name] = value.Value
		}
	}
	// The product says the kind, whatever a value says.
	out.Settings[settingKind] = kindOf(in.Type)
	return out
}

// check holds a datasource to where a token may be sent: plain HTTP only where the person opted in, a cloud only over
// HTTPS with the name of its instance, and a Grafana with its bearer token and the datasource that is asked through it.
func (d datasource) check() error { return d.checked(false) }

// checked is check, of which a datasource that is only tried may be a Grafana with no datasource yet: the test offers
// them.
func (d datasource) checked(unchosen bool) error {
	u, err := url.Parse(d.value(settingURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errAddress
	}
	if u.Scheme == "http" && d.value(settingInsecure) != "true" {
		return errPlain
	}
	switch d.kind() {
	case kindGrafana:
		uid := d.value(settingUID)
		chosen := datasourceUID.MatchString(uid) || unchosen && uid == ""
		if d.value(settingUsername) != "" || !chosen {
			return errSettings
		}
	case kindPrometheus:
	case kindCloud:
		if u.Scheme != "https" {
			return errAddress
		}
		if d.value(settingUsername) == "" {
			return errSettings
		}
	default:
		return errSettings
	}
	return nil
}

// elsewhere says whether another state of the datasource sends its token to another place or under another name. A value
// that its product does not have says neither.
func (d datasource) elsewhere(other datasource) bool {
	name := settingUsername
	if other.kind() == kindGrafana {
		name = settingUID
	}
	return slices.ContainsFunc([]string{settingURL, settingKind, name}, func(name string) bool {
		return d.value(name) != other.value(name)
	})
}

func form() signals.Form {
	field := func(name, display, help string, kind signals.SettingType, required bool) signals.SettingField {
		return signals.SettingField{Name: name, Display: display, Help: help, Type: kind, Required: required, Choices: nil}
	}
	of := func(name string, required bool, help, example string) signals.SourceField {
		return signals.SourceField{Name: name, Required: required, Help: help, Example: example}
	}
	product := func(id, name, description, icon string, needsSignIn bool, fields ...signals.SourceField) signals.SourceType {
		return signals.SourceType{
			ID: id, Name: name, Description: description, Icon: icon, Kinds: []signals.Kind{signals.KindSeries, signals.KindNumeric},
			Fields: fields, CredentialSlots: nil, SignInRequired: needsSignIn, TriesSignIn: true,
		}
	}
	insecure := of(settingInsecure, false, "", "")
	return signals.Form{
		Fields: []signals.SettingField{
			field(settingURL, "URL", "The address of the server.", signals.SettingURL, true),
			field(settingUID, "Data source inside Grafana", "The UID of the Prometheus data source that is asked through the Grafana.", signals.SettingText, false),
			field(settingUsername, "Username", "The username that the token or password is sent with.", signals.SettingText, false),
			field(settingInsecure, "Allow plain HTTP", "Send requests and the token without TLS.", signals.SettingBoolean, false),
		},
		CredentialSlots: []signals.CredentialSlot{{Name: Slot, Origins: nil}},
		Types: []signals.SourceType{
			product(kindPrometheus, "Prometheus", "A metrics server you run. Also Thanos, Mimir and VictoriaMetrics.", "SiPrometheus", false,
				of(settingURL, true, "The address of the server.", "https://prometheus.example.com"),
				of(settingUsername, false, "Only for a server with basic authentication.", ""), insecure),
			product(kindGrafana, "Grafana", "Reads the metrics your Grafana already has.", "SiGrafana", false,
				of(settingURL, true, "The address of the Grafana.", "https://grafana.example.com"),
				of(settingUID, true, "", ""), insecure),
			product(typeCloud, "Grafana Cloud", "The hosted metrics of a Grafana Cloud account.", "SiGrafana", true,
				of(settingURL, true, "The query address of your stack's Prometheus, without /api/v1.", "https://prometheus-prod-01-eu-west-0.grafana.net/api/prom"),
				of(settingUsername, true, "The instance ID of your metrics.", "123456")),
		},
	}
}

// loadLocked reads the saved datasources once. A file that cannot be read leaves the plugin with none and says so.
func (p *Provider) loadLocked() error {
	switch {
	case p.closed:
		return signals.Unavailable(errStopped)
	case p.loaded:
		return nil
	}
	root, err := p.openState()
	if err != nil {
		return err
	}
	defer root.Close()
	if err = state.RejectSymlink(root, stateFile); err != nil {
		return err
	}
	file, err := root.Open(stateFile)
	if errors.Is(err, fs.ErrNotExist) {
		p.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStateBytes+1))
	if err != nil {
		return err
	}
	var saved []datasource
	if len(data) > maxStateBytes || json.Unmarshal(data, &saved) != nil || len(saved) > signals.MaxDatasources {
		return errors.New("grafana: the saved datasources cannot be read")
	}
	p.datasources, p.loaded = saved, true
	return nil
}

// persist writes the datasources whole, so that a failure leaves what was there.
func (p *Provider) persist(next []datasource) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(data) > maxStateBytes {
		return signals.TooLarge(errSettings)
	}
	root, err := p.openState()
	if err != nil {
		return err
	}
	defer root.Close()
	const staged = stateFile + ".tmp"
	for _, name := range []string{staged, stateFile} {
		if err = state.RejectSymlink(root, name); err != nil {
			return err
		}
	}
	file, err := root.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, stateMode)
	if err != nil {
		return err
	}
	if err = file.Chmod(stateMode); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return root.Rename(staged, stateFile)
}

func (p *Provider) indexLocked(id string) int {
	return slices.IndexFunc(p.datasources, func(d datasource) bool { return d.ID == id })
}

// replaceLocked makes next the datasources once it is written, and retires the client of the one that changed.
func (p *Provider) replaceLocked(next []datasource, changed string) error {
	if err := p.persist(next); err != nil {
		return err
	}
	p.datasources = next
	p.epoch++
	p.retireLocked(changed)
	return nil
}

// retireLocked retires the client of a datasource, which cancels what it has in flight.
func (p *Provider) retireLocked(id string) {
	if old := p.clients[id]; old != nil {
		old.retire()
		delete(p.clients, id)
	}
}

func (p *Provider) save(ctx context.Context, in signals.Datasource) (signals.Datasource, error) {
	saved := datasourceOf(in)
	if err := saved.check(); err != nil {
		return signals.Datasource{}, signals.Invalid(err)
	}
	p.changing.Lock()
	defer p.changing.Unlock()
	// A token was bound for where it went until now. It goes nowhere else before a person binds it again. It is
	// forgotten before the change is written, so that a failure between the two leaves no token rather than a moved one.
	forgot, err := p.forgetBefore(ctx, saved.ID, saved.elsewhere)
	if err != nil {
		return signals.Datasource{}, err
	}
	if err = p.write(saved); forgot {
		err = p.forgetAfter(ctx, saved.ID, err)
	}
	if err != nil {
		return signals.Datasource{}, err
	}
	return saved.signals(), nil
}

// write saves the datasource, in place of the one of its id.
func (p *Provider) write(saved datasource) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return err
	}
	next := slices.Clone(p.datasources)
	if at := p.indexLocked(saved.ID); at >= 0 {
		next[at] = saved
	} else {
		if len(next) >= signals.MaxDatasources {
			return signals.TooLarge(errSettings)
		}
		next = append(next, saved)
	}
	return p.replaceLocked(next, saved.ID)
}

// forgetBefore has the host forget the token of the saved datasource of the id, where forgets says so of it. The host
// may wait for a person's keychain meanwhile: only the datasource is held back, which answers nothing until the change
// is made, and nothing else waits. Where it says that the token was forgotten, the datasource is held back until
// forgetAfter. changing is held.
func (p *Provider) forgetBefore(ctx context.Context, id string, forgets func(datasource) bool) (bool, error) {
	p.mu.Lock()
	err := p.loadLocked()
	at := -1
	if err == nil {
		at = p.indexLocked(id)
	}
	if at < 0 || !forgets(p.datasources[at]) {
		p.mu.Unlock()
		return false, err
	}
	p.moving = id
	p.retireLocked(id)
	p.mu.Unlock()
	if err = p.port.Forget(ctx, id); err != nil {
		p.release()
		return false, signals.Unavailable(err)
	}
	return true, nil
}

// forgetAfter forgets the token once more when the change is written: a binding that waited for the first time may
// have been saved since, for the address that the datasource had. A change that was not written left that address. The
// token goes although the caller gave up. changing is held.
func (p *Provider) forgetAfter(ctx context.Context, id string, written error) error {
	defer p.release()
	if written != nil {
		return written
	}
	if err := p.port.Forget(context.WithoutCancel(ctx), id); err != nil {
		return signals.Unavailable(err)
	}
	return nil
}

// release lets the datasource that is held back answer again.
func (p *Provider) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moving = ""
}

// remove removes a datasource, after the host forgot what was bound to it.
func (p *Provider) remove(ctx context.Context, id string) error {
	p.changing.Lock()
	defer p.changing.Unlock()
	forgot, err := p.forgetBefore(ctx, id, func(datasource) bool { return true })
	if err != nil || !forgot {
		return err
	}
	return p.forgetAfter(ctx, id, p.drop(id))
}

// drop removes the datasource of the id from those that are saved.
func (p *Provider) drop(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return err
	}
	at := p.indexLocked(id)
	if at < 0 {
		return nil
	}
	return p.replaceLocked(slices.Delete(slices.Clone(p.datasources), at, at+1), id)
}

func (p *Provider) list() ([]signals.Datasource, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]signals.Datasource, len(p.datasources))
	for i, saved := range p.datasources {
		out[i] = saved.signals()
	}
	return out, nil
}

// Configure does one operation on the datasources. The SDK's server has held a save and a test to the form.
func (p *Provider) Configure(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	var out signals.ConfigureResponse
	var err error
	// A save or a delete may wait for a person, which Close does not: it is not counted with what Close waits for, and
	// writes nothing once the provider is closed.
	if request.Save == nil && request.Delete == nil {
		done, beginErr := p.begin()
		if beginErr != nil {
			return out, beginErr
		}
		defer done()
	}
	switch {
	case request.Settings != nil:
		settings := form()
		out.Settings = &settings
	case request.List != nil:
		var list []signals.Datasource
		list, err = p.list()
		out.List = &signals.DatasourceList{Datasources: list}
	case request.Save != nil:
		var saved signals.Datasource
		saved, err = p.save(ctx, *request.Save)
		out.Saved = &saved
	case request.Delete != nil:
		err = p.remove(ctx, request.Delete.ID)
		out.Deleted = &signals.Deleted{}
	case request.Test != nil:
		out.Test, err = p.test(ctx, *request.Test)
	case request.Discover != nil:
		out.Discover, err = p.discover(ctx, *request.Discover)
	case request.Preview != nil:
		out.Preview, err = p.preview(ctx, request.Connection, *request.Preview)
	default:
		err = signals.Unsupported(errSettings)
	}
	if err != nil {
		return signals.ConfigureResponse{}, err
	}
	return out, nil
}

// Refuses is the test of a datasource that is refused for its address before any request is made, and nil for one that would be tried. The host asks it before it
// asks a person, so that no question is put about a datasource that nothing can be sent to.
func Refuses(in signals.Datasource) *signals.TestResult {
	d := datasourceOf(in)
	if err := d.checked(true); errors.Is(err, errAddress) {
		return refused(d.kind(), err)
	}
	return nil
}

// refused is the test of settings that are not allowed, of which nothing is sent. An address is named, and so is the switch that would allow a plain one, where the
// product has it.
func refused(kind string, err error) *signals.TestResult {
	out := newTrial()
	switch {
	case errors.Is(err, errPlain) && kind != kindCloud:
		out.result.Issues = []signals.SettingIssue{{Field: settingURL, Code: signals.IssueInvalid}, {Field: settingInsecure, Code: signals.IssueInvalid}}
		return &out.result
	case errors.Is(err, errAddress):
		return out.fail(settingURL, signals.IssueInvalid)
	}
	return out.fail("", signals.IssueInvalid)
}

// test tries the saved datasource of an id with its credential, and values that are not saved with the sign-in that the host lends them, or none.
func (p *Provider) test(ctx context.Context, in signals.Datasource) (*signals.TestResult, error) {
	var target call
	if in.ByID() {
		var err error
		if target, err = p.call(in.ID); err != nil {
			return nil, err
		}
	} else {
		unsaved := datasourceOf(in)
		if unsaved.kind() == kindCloud && unsaved.value(settingUsername) == "" {
			return newTrial().fail(settingUsername, signals.IssueRequired), nil
		}
		if err := unsaved.checked(true); err != nil {
			return refused(unsaved.kind(), err), nil
		}
		once := newGeneration(p.lifetime, p.roundTripper)
		defer once.retire()
		target = call{generation: once, target: unsaved, lease: nil, verbatim: false}
		// The host opened the lease of this id and slot for the one test.
		if in.WithSignIn() {
			target.lease = p.leaseOf(in.ID, in.CredentialSlot)
		}
	}
	result, late := target.try(ctx)
	// No issue says that a source was not read in time, which a read of it says as this.
	if in.ByID() && late {
		return nil, signals.DeadlineExceeded(errDeadline)
	}
	return result, nil
}

func seconds(micros int64) string {
	return strconv.FormatFloat(float64(micros)/float64(time.Second/time.Microsecond), 'f', 6, 64)
}

// discover reads the values of one label of one metric, with exact matchers alone.
func (p *Provider) discover(ctx context.Context, request signals.DiscoverRequest) (*signals.DiscoverResult, error) {
	if !labelName.MatchString(request.Label) {
		return nil, signals.Invalid(errSettings)
	}
	matchers := make([]string, 0, len(request.Matchers)+1)
	for _, matcher := range append(slices.Clone(request.Matchers), signals.Label{Key: "__name__", Value: request.Metric}) {
		if !labelName.MatchString(matcher.Key) {
			return nil, signals.Invalid(errSettings)
		}
		// A quoted string of Go is one of PromQL.
		matchers = append(matchers, matcher.Key+"="+strconv.Quote(matcher.Value))
	}
	target, err := p.call(request.Datasource)
	if err != nil {
		return nil, err
	}
	u, err := target.api("/api/v1/label/" + request.Label + "/values")
	if err != nil {
		return nil, signals.Unavailable(err)
	}
	u.RawQuery = url.Values{
		"start": {seconds(request.From)}, "end": {seconds(request.To)}, "limit": {strconv.Itoa(request.Limit + 1)},
		"match[]": {"{" + strings.Join(matchers, ",") + "}"},
	}.Encode()
	// The values are shown as they are.
	target.verbatim = true
	body, err := target.send(ctx, u, nil)
	if err != nil {
		return nil, signals.Unavailable(err)
	}
	var answer struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Status != "success" {
		return nil, signals.Unavailable(errFailed)
	}
	out := &signals.DiscoverResult{Values: make([]string, 0, min(len(answer.Data), request.Limit)), Truncated: len(answer.Data) > request.Limit}
	for _, value := range answer.Data[:min(len(answer.Data), request.Limit)] {
		if len(value) > signals.MaxLabelValueBytes {
			return nil, signals.Unavailable(errFailed)
		}
		out.Values = append(out.Values, value)
	}
	return out, nil
}

//go:build !server && !android

package keycustody

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file run the custody against a real D-Bus daemon, and most against a real gnome-keyring, each test with a bus
// and a home of its own. They need dbus-daemon and gnome-keyring-daemon, and they run only where the environment asks for them,
// which is a container:
//
//	OMNIVIEW_TEST_SECRET_SERVICE=1 go test ./internal/keycustody
const secretServiceTestEnv = "OMNIVIEW_TEST_SECRET_SERVICE"

func requireSecretServiceTest(t *testing.T) {
	t.Helper()
	if os.Getenv(secretServiceTestEnv) == "" {
		t.Skip("set " + secretServiceTestEnv + "=1 in a container with dbus-daemon and gnome-keyring")
	}
}

// startBus starts a D-Bus daemon of the test's own with the configuration arguments, and makes it the session bus of the test. The
// home directory and the runtime directory, which the services that the daemon activates take, are the test's too.
func startBus(t *testing.T, config ...string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	runtimeDir, err := os.MkdirTemp("", "run") // A socket path has a short limit, which the directory of a test's name can pass.
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(runtimeDir) })
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	daemon := exec.Command("dbus-daemon", append(config, "--nofork", "--print-address=1")...)
	out, err := daemon.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, daemon.Start())
	t.Cleanup(func() {
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	address = strings.TrimSpace(address)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	return address
}

// startBareBus is a bus that activates no service.
func startBareBus(t *testing.T) string {
	t.Helper()
	config := filepath.Join(t.TempDir(), "bus.conf")
	require.NoError(t, os.WriteFile(config, []byte(`<busconfig><type>session</type><listen>unix:tmpdir=/tmp</listen>`+
		`<auth>EXTERNAL</auth><policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600))
	return startBus(t, "--config-file="+config)
}

// startKeyring starts a bus with a gnome-keyring whose default keyring is unlocked, and returns a connection of the test's to it.
func startKeyring(t *testing.T) *dbus.Conn {
	t.Helper()
	startBus(t, "--session")
	unlock := exec.Command("gnome-keyring-daemon", "--daemonize", "--unlock", "--components=secrets")
	unlock.Stdin = strings.NewReader("throwaway")
	require.NoError(t, unlock.Run())
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	// The first call activates the service, which finds the daemon that holds the unlocked keyring.
	var keyring dbus.ObjectPath
	require.NoError(t, conn.Object(secretBusName, secretBusPath).Call(secretServiceName+".ReadAlias", 0, "default").Store(&keyring))
	require.NotEqual(t, noObject, keyring, "the keyring that the password unlocked is the default one")
	var pid uint32
	require.NoError(t, conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, secretBusName).Store(&pid))
	t.Cleanup(func() {
		_ = conn.Close()
		if process, findErr := os.FindProcess(int(pid)); findErr == nil {
			_ = process.Kill()
		}
	})
	return conn
}

// lockDefaultKeyring locks the default keyring of the service, as a person does in their keyring application.
func lockDefaultKeyring(t *testing.T, conn *dbus.Conn) {
	t.Helper()
	service := conn.Object(secretBusName, secretBusPath)
	var keyring, prompt dbus.ObjectPath
	require.NoError(t, service.Call(secretServiceName+".ReadAlias", 0, "default").Store(&keyring))
	var locked []dbus.ObjectPath
	require.NoError(t, service.Call(secretServiceName+".Lock", 0, []dbus.ObjectPath{keyring}).Store(&locked, &prompt))
	require.Contains(t, locked, keyring)
}

func secretCustody(t *testing.T) Custody {
	t.Helper()
	return ForProduction(newProductionMarker(t, "stable"))
}

func TestTheSecretServiceCustodyMeetsTheContractOfACustody(t *testing.T) {
	requireSecretServiceTest(t)
	startKeyring(t)

	testCustodyContract(t, secretCustody)
}

func TestARegistryTokenIsReplacedAndRemovedInTheSecretService(t *testing.T) {
	requireSecretServiceTest(t)
	conn := startKeyring(t)
	store := NewRegistryTokenStore()
	ctx := WithoutPrompts(t.Context())
	const account = "registry-account"

	require.NoError(t, store.Set(ctx, account, "first-token"))
	require.NoError(t, store.Set(ctx, account, "second-token"))
	got, err := store.Get(ctx, account)
	require.NoError(t, err)
	assert.Equal(t, "second-token", got)
	var open, shut []dbus.ObjectPath
	require.NoError(t, conn.Object(secretBusName, secretBusPath).Call(secretServiceName+".SearchItems", 0,
		map[string]string{"application": registryService, "account": account}).Store(&open, &shut))
	assert.Len(t, open, 1, "the second token took the place of the first")

	require.NoError(t, store.Delete(ctx, account))
	_, err = store.Get(ctx, account)
	require.ErrorIs(t, err, ErrNoKey)
}

func TestALockedKeyringIsLockedAndNeverAKeyThatIsGone(t *testing.T) {
	requireSecretServiceTest(t)
	conn := startKeyring(t)
	custody := secretCustody(t)
	scope := NewKeyID()
	key, err := custody.Create(t.Context(), scope)
	require.NoError(t, err)
	key.Destroy()
	lockDefaultKeyring(t, conn)
	quiet := WithoutPrompts(t.Context())

	for name, operate := range map[string]func() error{
		"open the key":                 func() error { _, openErr := custody.Open(quiet, scope); return openErr },
		"open a key that is not there": func() error { _, openErr := custody.Open(quiet, NewKeyID()); return openErr },
		"make a key":                   func() error { _, createErr := custody.Create(quiet, NewKeyID()); return createErr },
		"delete the key":               func() error { return custody.Delete(quiet, scope) },
	} {
		err = operate()

		require.ErrorIs(t, err, ErrLocked, name)
		assert.Equal(t, errKeyringLocked.sentence, Advice(err), name)
		assert.NotContains(t, err.Error(), string(scope), name)
	}

	// A person is asked, and here there is no display to ask on: gnome-keyring answers that the prompt was dismissed.
	_, err = custody.Open(t.Context(), scope)
	require.ErrorIs(t, err, ErrLocked)
	assert.Contains(t, Advice(err), "cannot show", "nobody dismissed a prompt that was never shown")
	var open, shut []dbus.ObjectPath
	require.NoError(t, conn.Object(secretBusName, secretBusPath).Call(secretServiceName+".SearchItems", 0,
		map[string]string{"application": "dev.omniview.credential-key.v1.stable", "account": string(scope)}).Store(&open, &shut))
	assert.Len(t, shut, 1, "and the key is still in the locked keyring")
}

func TestABusOrAServiceThatIsMissingIsSaidInWords(t *testing.T) {
	requireSecretServiceTest(t)
	for name, c := range map[string]struct {
		start    func(t *testing.T)
		sentence string
	}{
		"no session bus": {func(t *testing.T) {
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "nothing"))
		}, errNoSessionBus.sentence},
		"no Secret Service": {func(t *testing.T) { startBareBus(t) }, errNoSecretService.sentence},
	} {
		t.Run(name, func(t *testing.T) {
			c.start(t)
			custody := secretCustody(t)

			_, openErr := custody.Open(t.Context(), NewKeyID())
			_, createErr := custody.Create(t.Context(), NewKeyID())
			deleteErr := custody.Delete(t.Context(), NewKeyID())

			for _, err := range []error{openErr, createErr, deleteErr} {
				require.ErrorIs(t, err, ErrUnavailable)
				assert.Equal(t, c.sentence, Advice(err))
			}
		})
	}
}

// scriptedService is a Secret Service on a real bus that holds one item in a locked keyring, or answers nothing: what
// gnome-keyring cannot be made to do.
type scriptedService struct {
	conn *dbus.Conn
	// silent says that a search is never answered, and unfinished that a prompt is never completed.
	silent, unfinished bool
	// intruder is another connection, which tells the caller of a prompt that it was dismissed before the service answers.
	intruder *dbus.Conn
	// called is told of each search or prompt that has arrived.
	called  chan struct{}
	release chan struct{}
	mu      sync.Mutex
	locked  bool
	// callers is the connections that have searched, and dismissed is told of each prompt that a caller takes back.
	callers   map[dbus.Sender]struct{}
	dismissed chan struct{}
	// alias is the alias that a new collection was asked for under, creating says that the prompt that follows is the one that
	// makes it, refused that the person dismisses that one, and aliases is what SetAlias was asked for.
	alias             string
	creating, refused bool
	aliases           []string
	// algorithms is the sessions that were asked for, and open how many are not closed.
	algorithms []string
	open       int
	// closed is told of each session that is closed.
	closed chan struct{}
}

const (
	scriptedItem, scriptedPrompt  = dbus.ObjectPath("/item"), dbus.ObjectPath("/prompt")
	scriptedSession, scriptedMade = dbus.ObjectPath("/session"), dbus.ObjectPath("/collection/made")
)

func startScripted(t *testing.T, service *scriptedService) {
	t.Helper()
	startBareBus(t)
	serveScripted(t, service)
}

// serveScripted puts a service on the bus of the test.
func serveScripted(t *testing.T, service *scriptedService) {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	service.conn, service.called, service.release, service.locked = conn, make(chan struct{}, 8), make(chan struct{}), true
	service.callers, service.dismissed, service.closed = map[dbus.Sender]struct{}{}, make(chan struct{}, 8), make(chan struct{}, 32)
	t.Cleanup(func() {
		close(service.release)
		_ = conn.Close()
	})
	methods := map[dbus.ObjectPath]map[string]map[string]any{
		secretBusPath: {secretServiceName: {
			"SearchItems": service.search, "Unlock": service.unlock, "OpenSession": service.openSession,
			"CreateCollection": service.createCollection, "SetAlias": service.setAlias,
		}},
		scriptedSession: {"org.freedesktop.Secret.Session": {"Close": service.closeSession}},
		scriptedItem:    {secretItemName: {"GetSecret": service.get}},
		scriptedPrompt:  {secretPromptName: {"Prompt": service.prompt, "Dismiss": service.dismiss}},
	}
	for path, interfaces := range methods {
		for name, table := range interfaces {
			require.NoError(t, conn.ExportMethodTable(table, path, name))
		}
	}
	reply, err := conn.RequestName(secretBusName, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
}

func (s *scriptedService) createCollection(_ map[string]dbus.Variant, alias string) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alias, s.creating = alias, true
	return noObject, scriptedPrompt, nil
}

func (s *scriptedService) dismiss() *dbus.Error {
	s.dismissed <- struct{}{}
	return nil
}

func (s *scriptedService) seen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.callers)
}

func (s *scriptedService) search(caller dbus.Sender, _ map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	s.mu.Lock()
	s.callers[caller] = struct{}{}
	s.mu.Unlock()
	if s.silent {
		s.called <- struct{}{}
		<-s.release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked {
		return nil, []dbus.ObjectPath{scriptedItem}, nil
	}
	return []dbus.ObjectPath{scriptedItem}, nil, nil
}

func (s *scriptedService) unlock([]dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return nil, scriptedPrompt, nil
}

// prompt completes as a person who unlocks the keyring does, unless the prompt is one that nobody sees.
func (s *scriptedService) prompt(caller dbus.Sender, _ string) *dbus.Error {
	s.mu.Lock()
	intruder := s.intruder
	s.mu.Unlock()
	if intruder != nil {
		if err := forgeDismissal(intruder, string(caller)); err != nil {
			return dbus.MakeFailedError(err)
		}
	}
	if s.unfinished {
		s.called <- struct{}{}
		return nil
	}
	s.mu.Lock()
	s.locked = false
	refused, result := s.creating && s.refused, dbus.MakeVariant("")
	if s.creating {
		result = dbus.MakeVariant(scriptedMade)
	}
	s.mu.Unlock()
	if err := s.conn.Emit(scriptedPrompt, secretPromptCompleted, refused, result); err != nil {
		return dbus.MakeFailedError(err)
	}
	return nil
}

// forgeDismissal sends the caller the signal of a dismissed prompt from a connection that is not the service's. The call after it
// returns once the bus has passed the signal on.
func forgeDismissal(from *dbus.Conn, caller string) error {
	signal := &dbus.Message{
		Type: dbus.TypeSignal,
		Headers: map[dbus.HeaderField]dbus.Variant{ //nolint:exhaustive // The headers of a signal to one connection.
			dbus.FieldDestination: dbus.MakeVariant(caller), dbus.FieldPath: dbus.MakeVariant(scriptedPrompt),
			dbus.FieldInterface: dbus.MakeVariant(secretPromptName), dbus.FieldMember: dbus.MakeVariant("Completed"),
			dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(true, dbus.MakeVariant(""))),
		},
		Body: []any{true, dbus.MakeVariant("")},
	}
	if call := from.Send(signal, nil); call != nil && call.Err != nil {
		return call.Err
	}
	var id string
	return from.BusObject().Call("org.freedesktop.DBus.GetId", 0).Store(&id)
}

// openSession offers the "plain" algorithm alone, and refuses another as KWallet does without the package that it encrypts with.
func (s *scriptedService) openSession(algorithm string, _ dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.algorithms = append(s.algorithms, algorithm)
	if algorithm != "plain" {
		return dbus.MakeVariant(""), noObject, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", nil)
	}
	s.open++
	return dbus.MakeVariant(""), scriptedSession, nil
}

func (s *scriptedService) closeSession() *dbus.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
	s.closed <- struct{}{}
	return nil
}

func (s *scriptedService) setAlias(name string, collection dbus.ObjectPath) *dbus.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aliases = append(s.aliases, name+"="+string(collection))
	return nil
}

func (s *scriptedService) get(session dbus.ObjectPath) (sessionSecret, *dbus.Error) {
	value := make([]byte, KeySize)
	value[0] = 1
	return sessionSecret{Session: session, Parameters: nil, Value: value, ContentType: "application/octet-stream"}, nil
}

func TestAPromptThatAPersonAnswersUnlocksTheKeyring(t *testing.T) {
	requireSecretServiceTest(t)
	startScripted(t, &scriptedService{})

	key, err := secretCustody(t).Open(t.Context(), NewKeyID())

	require.NoError(t, err)
	key.Destroy()
}

// The wait for a reply is bounded by the caller's context, and by a limit of its own for a caller that sets none. The limit here
// is ended by the test, once the service has the call.
func TestAServiceThatNeverAnswersIsSaidInWords(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{silent: true}
	startScripted(t, service)
	var mu sync.Mutex
	var cancels []context.CancelFunc
	limit := func(ctx context.Context) (context.Context, context.CancelFunc) {
		bounded, cancel := context.WithCancel(ctx)
		mu.Lock()
		cancels = append(cancels, cancel)
		mu.Unlock()
		return bounded, cancel
	}
	custody, err := newKeystoreCustody(secretKeystore, newSecretService(&busLink{connect: connectSessionBus}, limit), newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	go func() {
		<-service.called
		mu.Lock()
		defer mu.Unlock()
		cancels[len(cancels)-1]()
	}()

	_, err = custody.Open(t.Context(), NewKeyID())

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errSecretServiceSilent.sentence, Advice(err))
}

func TestACallerThatGivesUpOnAPromptIsLetGoAndSoIsTheNext(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{unfinished: true}
	startScripted(t, service)
	custody := secretCustody(t)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-service.called
		cancel()
	}()

	_, err := custody.Open(ctx, NewKeyID())

	require.ErrorIs(t, err, context.Canceled)
	// The gate is free once the call that was given up on has ended.
	require.NoError(t, processGate.enter(t.Context()))
	processGate.leave()
	// GNOME Keyring 46.1 aborts on a Dismiss of its unlock prompt, so the prompt is left to the person.
	assert.Empty(t, service.dismissed)
}

func TestAPromptWhoseKeyringApplicationGoesAwayEnds(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{unfinished: true}
	startScripted(t, service)
	go func() {
		<-service.called
		_, _ = service.conn.ReleaseName(secretBusName) // The application quits with its prompt open.
	}()

	_, err := secretCustody(t).Open(t.Context(), NewKeyID())

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errSecretServiceSilent.sentence, Advice(err))
}

func TestOnlyTheServiceCompletesItsPrompt(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{}
	startScripted(t, service)
	intruder, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { _ = intruder.Close() })
	service.mu.Lock()
	service.intruder = intruder
	service.mu.Unlock()

	key, err := secretCustody(t).Open(t.Context(), NewKeyID())

	require.NoError(t, err, "a signal of another process is not the answer of the person")
	key.Destroy()
}

// The connect of the library takes no time limit. The limit here is ended by the test, once the connect is under way.
func TestAConnectThatNeverReturnsIsGivenUp(t *testing.T) {
	requireSecretServiceTest(t)
	connecting, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var end context.CancelFunc
	limit := func(ctx context.Context) (context.Context, context.CancelFunc) {
		var bounded context.Context
		bounded, end = context.WithCancel(ctx)
		return bounded, end
	}
	go func() {
		<-connecting
		end()
	}()

	_, status := dialSessionBus(t.Context(), limit, func(context.Context) (*dbus.Conn, error) {
		close(connecting)
		<-release
		return nil, context.Canceled
	})

	assert.Equal(t, secretNoAnswer, status)
}

// KeePassXC remembers what a person allowed for each connection to the bus, so the process has one.
func TestTheCallsOfTheProcessAreMadeOnOneConnection(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{}
	startScripted(t, service)
	custody := secretCustody(t)

	for range 10 {
		key, err := custody.Open(t.Context(), NewKeyID())
		require.NoError(t, err)
		key.Destroy()
	}

	assert.Equal(t, 1, service.seen())
}

// A service that is started again has none of the sessions of the one before: the calls go on, over a connection anew.
func TestAKeyringApplicationThatIsStartedAgainIsAskedAnew(t *testing.T) {
	requireSecretServiceTest(t)
	first := &scriptedService{}
	startScripted(t, first)
	custody := secretCustody(t)
	key, err := custody.Open(t.Context(), NewKeyID())
	require.NoError(t, err)
	key.Destroy()
	_, err = first.conn.ReleaseName(secretBusName)
	require.NoError(t, err)
	second := &scriptedService{}
	serveScripted(t, second)

	key, err = custody.Open(t.Context(), NewKeyID())

	require.NoError(t, err)
	key.Destroy()
	assert.Equal(t, 1, second.seen())
	assert.Equal(t, 1, first.seen())
}

// KWallet writes the alias that a creation is asked for before the person has answered, and keeps it when they cancel: the
// default then names a wallet that does not exist. The keyring is made without an alias, and is made the default once it is there.
func TestTheDefaultKeyringIsNamedOnlyOnceItIsThere(t *testing.T) {
	requireSecretServiceTest(t)
	for name, c := range map[string]struct {
		refused bool
		status  int32
		aliases []string
	}{
		"the person makes it":   {false, secretOK, []string{"default=" + string(scriptedMade)}},
		"the person cancels it": {true, secretDismissed, nil},
	} {
		t.Run(name, func(t *testing.T) {
			service := &scriptedService{refused: c.refused}
			startScripted(t, service)
			session, status := dialSessionBus(t.Context(), replyLimit, connectSessionBus)
			require.Equal(t, secretOK, status)
			defer session.close()

			status = session.createKeyring(t.Context())

			assert.Equal(t, c.status, status)
			service.mu.Lock()
			defer service.mu.Unlock()
			assert.Empty(t, service.alias)
			assert.Equal(t, c.aliases, service.aliases)
		})
	}
}

// KWallet without the package that it encrypts with refuses every other algorithm, and a session that is not closed stays with the
// service for as long as the connection, which is the process's.
func TestEveryValueCrossesInAPlainSessionThatIsClosed(t *testing.T) {
	requireSecretServiceTest(t)
	service := &scriptedService{}
	startScripted(t, service)
	custody := secretCustody(t)

	for range 3 {
		key, err := custody.Open(t.Context(), NewKeyID())
		require.NoError(t, err)
		key.Destroy()
	}

	for range 3 {
		<-service.closed
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	assert.Equal(t, []string{"plain", "plain", "plain"}, service.algorithms)
	assert.Zero(t, service.open)
}

// A service that is frozen is waited for once. What waited behind that call, and what comes after it, is told at once, until the
// service answers again.
func TestAFrozenServiceIsWaitedForOnce(t *testing.T) {
	requireSecretServiceTest(t)
	conn := startKeyring(t)
	var pid uint32
	require.NoError(t, conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, secretBusName).Store(&pid))
	keyring, err := os.FindProcess(int(pid))
	require.NoError(t, err)
	monitor, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { _ = monitor.Close() })
	searches := make(chan *dbus.Message, 8)
	require.NoError(t, monitor.BusObject().Call("org.freedesktop.DBus.Monitoring.BecomeMonitor", 0,
		[]string{"type='method_call',member='SearchItems'"}, uint32(0)).Err)
	monitor.Eavesdrop(searches)
	// The waits for a reply end when the test says so, and never by themselves.
	var mu sync.Mutex
	var waits []context.CancelFunc
	link := &busLink{connect: connectSessionBus}
	custody, err := newKeystoreCustody(secretKeystore, newSecretService(link, func(ctx context.Context) (context.Context, context.CancelFunc) {
		bounded, cancel := context.WithCancel(ctx)
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, cancel)
		return bounded, cancel
	}), newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	scope := NewKeyID()
	key, err := custody.Create(t.Context(), scope)
	require.NoError(t, err)
	key.Destroy()
	for len(searches) > 0 {
		<-searches
	}
	require.NoError(t, keyring.Signal(syscall.SIGSTOP))
	t.Cleanup(func() { _ = keyring.Signal(syscall.SIGCONT) })
	answers := make(chan error, 2)
	open := func(ctx context.Context) {
		_, openErr := custody.Open(ctx, scope)
		answers <- openErr
	}
	go open(t.Context())
	<-searches // The first call is on its way to the frozen service.
	queued := &waitingContext{Context: t.Context(), waits: make(chan struct{})}
	go open(queued)
	<-queued.waits
	mu.Lock()
	for _, end := range waits {
		end()
	}
	mu.Unlock()
	for range 2 {
		answer := <-answers
		require.ErrorIs(t, answer, ErrUnavailable)
		require.Equal(t, errSecretServiceSilent.sentence, Advice(answer))
	}

	_, err = custody.Open(t.Context(), scope) // Nothing ends a wait of this one: it must not start one.

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errSecretServiceSilent.sentence, Advice(err))
	require.NoError(t, keyring.Signal(syscall.SIGCONT))
	link.mu.Lock()
	answered := link.frozen
	link.mu.Unlock()
	<-answered
	key, err = custody.Open(t.Context(), scope)
	require.NoError(t, err, "and the service is asked again once it has answered")
	key.Destroy()
}

// gnome-keyring of a new user has no default keyring. A person's save asks it to make one; here there is no display to ask on.
func TestANewUsersSaveAsksGNOMEKeyringForADefaultKeyring(t *testing.T) {
	requireSecretServiceTest(t)
	startBus(t, "--session")
	custody := secretCustody(t)

	_, err := custody.Create(t.Context(), NewKeyID())

	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, err, ErrNotSeen)
	assert.Equal(t, errNoDefaultKeyring.sentence, Advice(err))
}

// gnome-keyring lists the keyring that lasts as long as the session beside those that are kept, and it is not one of them.
func TestTheKeyringOfTheSessionIsNotOneThatIsKept(t *testing.T) {
	requireSecretServiceTest(t)
	kept := func() []string {
		session, status := dialSessionBus(t.Context(), replyLimit, connectSessionBus)
		require.Equal(t, secretOK, status)
		defer session.close()
		keyrings, status := session.keyrings(t.Context())
		require.Equal(t, secretOK, status)
		return keyrings
	}
	t.Run("a new user", func(t *testing.T) {
		startBus(t, "--session")
		assert.Empty(t, kept())
	})
	t.Run("a user with a login keyring", func(t *testing.T) {
		startKeyring(t)
		assert.Equal(t, []string{"/org/freedesktop/secrets/collection/login"}, kept())
	})
}

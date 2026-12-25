package keycustody

import (
	"context"
	"fmt"
	"slices"
)

// The statuses of a Secret Service, as the client of this package tells them apart.
const (
	secretOK int32 = iota
	// secretNoItem says that there is certainly no item of the name: none was found, and no keyring is locked.
	secretNoItem
	secretItemExists
	secretNoBus
	secretNoService
	secretNoKeyring
	secretLocked
	// secretOtherLocked says that none was found, and a keyring other than the default one is locked.
	secretOtherLocked
	secretNotSupported
	// secretNotAllowed says that the application keeps items shut, in a keyring that is not locked.
	secretNotAllowed
	secretDismissed
	secretNoAnswer
	secretFailed
)

var (
	errNoSessionBus = &cause{is: ErrUnavailable, sentence: "Omniview cannot reach a D-Bus session bus, so it cannot ask a Secret " +
		"Service to protect credentials. Start Omniview from a desktop session, then try again."}
	errNoSecretService = &cause{is: ErrUnavailable, sentence: "No Secret Service is running, so credentials cannot be read or " +
		"saved. Install and start GNOME Keyring, KWallet or KeePassXC, then try again."}
	errNoDefaultKeyring = &cause{is: fmt.Errorf("%w: %w", ErrUnavailable, ErrNotSeen), sentence: "The Secret Service has no " +
		"default keyring, so credentials cannot be read or saved. Set one of your keyrings as the default, or create one, in your " +
		"keyring application, then try again."}
	errKeyringLocked = &cause{is: ErrLocked, sentence: "The keyring is locked, so credentials cannot be read or saved. Unlock it, " +
		"then try again."}
	errKeyringOtherLocked = &cause{is: fmt.Errorf("%w: %w", ErrLocked, ErrNotSeen), sentence: "A keyring other than the default one is locked, so Omniview cannot " +
		"tell what is saved in it. Unlock your other keyrings, then try again."}
	errNotAllowed = &cause{is: ErrLocked, sentence: "The keyring application has not allowed Omniview to read this yet. Save it " +
		"again and allow access when asked, or turn off access confirmation in the keyring application."}
	errKeyNotHere = &cause{is: ErrNoKey, sentence: "The keyring application that is running now has no key for these " +
		"credentials. If you changed desktop or keyring application, start the earlier one before you reset the credential store, " +
		"which erases every stored credential."}
	errPromptUp = &cause{is: ErrLocked, sentence: "A prompt of your keyring is waiting for an answer, so credentials cannot be " +
		"read or saved yet. Answer it, then try again."}
	errKeyringDismissed = &cause{is: ErrLocked, sentence: "The keyring was not unlocked: its password prompt was dismissed, or " +
		"this desktop cannot show it, so credentials cannot be read or saved. Try again, or unlock it in your keyring application."}
	errSecretServiceSilent = &cause{is: ErrUnavailable, sentence: "The Secret Service did not answer, so credentials cannot be " +
		"read or saved. Check that your keyring application is running and is not waiting in another window, then try again."}
	errSecretServiceFailed = &cause{is: ErrUnavailable, sentence: "The Secret Service answered with an error, so credentials " +
		"cannot be read or saved. Check your keyring application, then try again."}
)

var secretKeystore = keystore{kind: KindLinuxSecretService, classify: classifySecret, noAnswer: secretNoAnswer, dismissed: secretDismissed} //nolint:gochecknoglobals // Immutable.

// classifySecret is classify for the statuses of a Secret Service.
func classifySecret(operation keychainOperation, status int32) error {
	switch {
	case status == secretOK, status == secretNoItem && operation == operationDelete:
		return nil
	case status == secretNoItem && operation == operationOpen:
		return errKeyNotHere
	case status == secretItemExists && operation == operationCreate:
		return ErrKeyExists
	}
	switch status {
	case secretNoBus:
		return errNoSessionBus
	case secretNoService:
		return errNoSecretService
	case secretNoKeyring:
		return errNoDefaultKeyring
	case secretLocked:
		return errKeyringLocked
	case secretOtherLocked:
		return errKeyringOtherLocked
	case secretNotAllowed:
		return errNotAllowed
	case secretDismissed:
		return errKeyringDismissed
	case secretNoAnswer:
		return errSecretServiceSilent
	default:
		return errSecretServiceFailed
	}
}

// secretSession is one connection to a Secret Service. An object is named by its D-Bus path. Every method answers a status.
type secretSession interface {
	// defaultKeyring is the collection that the alias "default" names, or "" when there is none.
	defaultKeyring(ctx context.Context) (string, int32)
	// keyrings is the collections that are kept: not the one that lasts only as long as the session.
	keyrings(ctx context.Context) ([]string, int32)
	// createKeyring makes the default keyring, which the service asks the person about with a prompt of its own.
	createKeyring(ctx context.Context) int32
	// lockedKeyrings is the collections that are locked.
	lockedKeyrings(ctx context.Context) ([]string, int32)
	// search is the items that have the attributes: those that can be read now, and those in a locked keyring.
	search(ctx context.Context, attributes map[string]string) (open, shut []string, status int32)
	// unlock unlocks the objects, which raises the service's prompt unless interactive is false: it answers secretLocked then.
	unlock(ctx context.Context, objects []string, interactive bool) int32
	secret(ctx context.Context, item string) ([]byte, int32)
	create(ctx context.Context, keyring, label string, attributes map[string]string, secret []byte, replace, interactive bool) int32
	// set puts the secret in an item that is there.
	set(ctx context.Context, item string, secret []byte) int32
	delete(ctx context.Context, item string, interactive bool) int32
	close()
}

// secretRegistryTokens is the registry token store over a Secret Service.
type secretRegistryTokens struct{ *registryTokens }

// PromptsForAPerson says that a person's own action may raise the keyring's prompt for a read (RegistryReadContext).
func (secretRegistryTokens) PromptsForAPerson() {}

// secretService is the keychainAPI over a Secret Service: each call has a connection of its own.
type secretService struct {
	dial func(ctx context.Context) (secretSession, int32)
}

var _ replaceableKeychain = secretService{dial: nil}

func attributesOf(item keychainItem) map[string]string {
	return map[string]string{"application": item.service, "account": item.account}
}

// find is the items of the name. It answers secretNoItem only when that is certain: a keyring that is locked may hide its items,
// and a service with no default keyring may not have opened the one that holds them, and neither is a key that is gone.
func find(ctx context.Context, session secretSession, item keychainItem, interactive bool) ([]string, []string, int32) {
	for unlocked := false; ; unlocked = true {
		open, shut, status := session.search(ctx, attributesOf(item))
		if status != secretOK || len(open)+len(shut) > 0 {
			return open, shut, status
		}
		keyring, asked := session.defaultKeyring(ctx)
		if asked != secretOK {
			return nil, nil, asked
		}
		if keyring == "" {
			return nil, nil, secretNoKeyring
		}
		locked, status := session.lockedKeyrings(ctx)
		if status != secretOK {
			return nil, nil, status
		}
		if len(locked) == 0 {
			return nil, nil, secretNoItem
		}
		// A person is asked for the default keyring, where an item is made, and for no other.
		if !slices.Contains(locked, keyring) {
			return nil, nil, secretOtherLocked
		}
		if unlocked {
			return nil, nil, secretLocked
		}
		if status = session.unlock(ctx, []string{keyring}, interactive); status != secretOK {
			return nil, nil, status
		}
	}
}

// unlockItems unlocks items that are shut. An application may keep items of an unlocked keyring shut until it has allowed the
// one that asks (KeePassXC, for each connection), which is not a locked keyring, and is told apart.
func unlockItems(ctx context.Context, session secretSession, items []string, interactive bool) int32 {
	status := session.unlock(ctx, items, interactive)
	if status != secretLocked {
		return status
	}
	if locked, asked := session.lockedKeyrings(ctx); asked == secretOK && len(locked) == 0 {
		return secretNotAllowed
	}
	return status
}

// with runs fn over a connection.
func (s secretService) with(ctx context.Context, fn func(secretSession) int32) int32 {
	session, status := s.dial(ctx)
	if status != secretOK {
		return status
	}
	defer session.close()
	return fn(session)
}

// setFound puts the secret in every item of the name that is there, in whatever keyring it is: the default may have changed since
// it was made, and a second item beside it could answer a later read with the old secret. It says whether there was one.
func setFound(ctx context.Context, session secretSession, item keychainItem, secret []byte, interactive bool) (bool, int32) {
	open, shut, status := session.search(ctx, attributesOf(item))
	if status != secretOK {
		return false, status
	}
	if len(shut) > 0 {
		if status = unlockItems(ctx, session, shut, interactive); status != secretOK {
			return false, status
		}
	}
	for _, found := range append(open, shut...) {
		if status = session.set(ctx, found, secret); status != secretOK {
			return false, status
		}
	}
	return len(open)+len(shut) > 0, secretOK
}

// firstKeyring makes the default keyring of a person who has no keyring at all, and answers its path. Where there is one that is
// not the default, it may be the person's own, which a second beside it would leave unused: nothing is made, and the answer is "".
func firstKeyring(ctx context.Context, session secretSession) (string, int32) {
	kept, status := session.keyrings(ctx)
	if status != secretOK || len(kept) > 0 {
		return "", status
	}
	switch status = session.createKeyring(ctx); status {
	case secretOK:
		return session.defaultKeyring(ctx)
	case secretDismissed:
		return "", secretNoKeyring
	default:
		return "", status
	}
}

// put makes an item in the default keyring, which it unlocks first. With replace, an item of the name that is there takes the
// secret instead (setFound).
func put(ctx context.Context, session secretSession, item keychainItem, secret []byte, replace, interactive bool) int32 {
	if replace {
		if found, status := setFound(ctx, session, item, secret, interactive); found || status != secretOK {
			return status
		}
	}
	keyring, status := session.defaultKeyring(ctx)
	if status == secretOK && keyring == "" && interactive {
		// A new user has none: this is the person's own save, which is what may ask for one.
		keyring, status = firstKeyring(ctx, session)
	}
	if status != secretOK {
		return status
	}
	if keyring == "" {
		return secretNoKeyring
	}
	if status = session.unlock(ctx, []string{keyring}, interactive); status != secretOK {
		return status
	}
	if !replace {
		// The service makes a second item of the same attributes and does not refuse it, so the look is made here.
		open, shut, searched := session.search(ctx, attributesOf(item))
		if searched != secretOK {
			return searched
		}
		if len(open)+len(shut) > 0 {
			return secretItemExists
		}
	}
	return session.create(ctx, keyring, item.label, attributesOf(item), secret, replace, interactive)
}

func (s secretService) add(ctx context.Context, item keychainItem, secret []byte, interactive bool) int32 {
	return s.with(ctx, func(session secretSession) int32 { return put(ctx, session, item, secret, false, interactive) })
}

func (s secretService) replace(ctx context.Context, item keychainItem, secret []byte, interactive bool) int32 {
	return s.with(ctx, func(session secretSession) int32 { return put(ctx, session, item, secret, true, interactive) })
}

func (s secretService) read(ctx context.Context, item keychainItem, buffer []byte, interactive bool) (int, int32) {
	length := 0
	status := s.with(ctx, func(session secretSession) int32 {
		open, shut, status := find(ctx, session, item, interactive)
		if status != secretOK {
			return status
		}
		if len(open) == 0 {
			if status = unlockItems(ctx, session, shut, interactive); status != secretOK {
				return status
			}
			open = shut
		}
		secret, status := session.secret(ctx, open[0])
		defer clear(secret)
		copy(buffer, secret)
		length = len(secret)
		return status
	})
	return length, status
}

func (s secretService) remove(ctx context.Context, item keychainItem, interactive bool) int32 {
	return s.with(ctx, func(session secretSession) int32 {
		open, shut, status := find(ctx, session, item, interactive)
		if status != secretOK {
			return status
		}
		if len(shut) > 0 {
			if status = unlockItems(ctx, session, shut, interactive); status != secretOK {
				return status
			}
		}
		for _, found := range append(open, shut...) {
			if status = session.delete(ctx, found, interactive); status != secretOK {
				return status
			}
		}
		return secretOK
	})
}

package resource

import (
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/omniview/internal/telemetry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// namesOfSecrets are names whose value is hidden in every place: as a member, as the label of a pair and before "=".
const namesOfSecrets = `DB_PASS MYSQL_PASS POSTGRES_PASS SMTP_PASS REDIS_PASS USER_PASS ADMIN_PASS DB_PWD ADMIN_PWD GH_PAT GITHUB_PAT GITLAB_PAT
	AZURE_DEVOPS_EXT_PAT SENTRY_DSN DATABASE_DSN MYSQL_DSN APP_DSN REDIS_CREDS REGISTRY_CREDS ENCRYPTION_KEY DATA_ENCRYPTION_KEY SIGNING_KEY JWT_SIGNING_KEY
	MASTER_KEY RAILS_MASTER_KEY AUTH_KEY HMAC_KEY AZURE_STORAGE_ACCOUNT_KEY SECRET_KEY_BASE SECRET_KEY SSH_PASSPHRASE KEY_PASSPHRASE DB_PASSWORD MYSQL_ROOT_PASSWORD
	GITHUB_TOKEN AWS_SESSION_TOKEN AWS_SECRET_ACCESS_KEY CLIENT_SECRET API_KEY STRIPE_API_KEY SSH_PRIVATE_KEY JWT_SECRET REFRESH_TOKEN VAULT_CREDENTIAL`

// namesOfOthers are names whose value stays readable in every place.
const namesOfOthers = `PASS PASSENGER PASSENGER_COUNT COMPASS COMPASS_URL BYPASS BYPASS_CACHE PASSED PASSIVE_MODE PATH GOPATH PATCH PATCH_VERSION PATTERN URL_PATTERN COMPAT
	COMPAT_MODE MONKEY KEYBOARD KEYBOARD_LAYOUT PRIMARY_KEY PARTITION_KEY PUBLIC_KEY SORT_KEY KEY_NAME FOREIGN_KEY CACHE_KEY OBJECT_KEY ENCRYPTION_KEY_ID MASTER_KEY_ID
	ENCRYPTION_KEY_ARN PASS_COUNT PASS_RATE PAT_ID DSN_HOST CREDS_STORE AUTHOR DISPATCH_MODE PATIENT DATABASE_HOST LOG_LEVEL REGION`

// namesOfSettings are names that the rule has always hidden, though their value may be harmless.
const namesOfSettings = `TOKEN_COUNT TOKEN_TTL TOKEN_TYPE TOKEN_LIMIT PASSWORD_POLICY PASSWORD_MIN_LENGTH SECRET_ROTATION COOKIE_POLICY CREDENTIAL_TYPE SIGNATURE_ALGORITHM
	MAX_TOKENS SECRET_NAME SECRET_ID TOKENIZER SECRETARY PWD`

// spellings are the ways that a name of capitals is written: as it is, in small letters, with hyphens, and in camel case.
func spellings(name string) []string {
	lower := strings.ToLower(name)
	var camel, pascal strings.Builder
	for i, word := range strings.Split(lower, "_") {
		title := strings.ToUpper(word[:1]) + word[1:]
		pascal.WriteString(title)
		if i == 0 {
			title = word
		}
		camel.WriteString(title)
	}
	return []string{name, lower, strings.ReplaceAll(lower, "_", "-"), camel.String(), pascal.String()}
}

// hidersOfNames are the places that go by the name of a value. Each says whether it hides the value of a name.
func hidersOfNames(t *testing.T) map[string]func(name string) bool {
	t.Helper()
	const value = "plain"
	pair := func(name string) resourcev2.Value {
		return coveredObject(map[string]resourcev2.Value{"Env": coveredList(coveredObject(map[string]resourcev2.Value{"Name": coveredText(name), "Value": coveredText(value)}))})
	}
	member := func(name string) resourcev2.Value {
		return coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{name: coveredText(value)})})
	}
	line := func(name string) resourcev2.Value {
		return coveredObject(map[string]resourcev2.Value{"Env": coveredList(coveredText(name + "=" + value))})
	}
	// Pages, the questions of a write and the columns of a list share this one.
	page := func(of func(string) resourcev2.Value) func(string) bool {
		return func(name string) bool { return len(concealedOf(of(name), resourcecatalog.WriteOnly{})) != 0 }
	}
	agent := func(of func(string) resourcev2.Value) func(string) bool {
		return func(name string) bool {
			encoded, err := json.Marshal(of(name))
			require.NoError(t, err)
			return !strings.Contains(string(agentout.RedactJSON(encoded)), value)
		}
	}
	logged := func(field func(name string) zap.Field) func(string) bool {
		return func(name string) bool {
			core, logs := observer.New(zapcore.DebugLevel)
			require.NoError(t, telemetry.NewRedactingCore(core).Write(zapcore.Entry{Message: "m"}, []zapcore.Field{field(name)}))
			encoded, err := json.Marshal(logs.All()[0].ContextMap())
			require.NoError(t, err)
			return !strings.Contains(string(encoded), value)
		}
	}
	return map[string]func(string) bool{
		"page, member": page(member), "page, pair": page(pair), "page, text": page(line),
		"agent, member": agent(member), "agent, pair": agent(pair), "agent, text": agent(line),
		"log, field": logged(func(name string) zap.Field { return zap.String(name, value) }),
		"log, map":   logged(func(name string) zap.Field { return zap.Any("env", map[string]string{name: value}) }),
		"log, pair":  logged(func(name string) zap.Field { return zap.Any("env", map[string]string{"Name": name, "Value": value}) }),
		"log, text":  func(name string) bool { return devdiag.Redact("run "+name+"="+value) != "run "+name+"="+value },
	}
}

// One table for every place that goes by the name of a value.
func TestANameIsJudgedAlikeInEveryPlace(t *testing.T) {
	secrets, others := strings.Fields(namesOfSecrets), strings.Fields(namesOfOthers)
	require.GreaterOrEqual(t, len(secrets), 40)
	require.GreaterOrEqual(t, len(others), 40)
	for place, hides := range hidersOfNames(t) {
		t.Run(place, func(t *testing.T) {
			for _, name := range secrets {
				written := spellings(name)
				if strings.HasSuffix(place, "text") {
					written = written[:2] // A text goes by an underscore.
				}
				for _, spelled := range written {
					assert.True(t, hides(spelled), "%q is shown", spelled)
				}
			}
			for _, name := range others {
				for _, spelled := range spellings(name) {
					assert.False(t, hides(spelled), "%q is hidden", spelled)
				}
			}
		})
	}
}

// hiddenBefore is what each place hid before the words that end a name were added: a copy of that rule, which stays as it is.
func hiddenBefore(place, name string) bool {
	lower := strings.ToLower(name)
	joined := strings.NewReplacer("-", "", "_", "", ".", "").Replace(lower)
	contains := func(words string) bool {
		return slices.ContainsFunc(strings.Fields(words), func(word string) bool { return strings.Contains(joined, word) })
	}
	named := regexp.MustCompile(`(?i:token|password|passwd|secret|authorization|api[_-]?key|access[_-]?key|credential|signature|private[_-]?key|client[_-]?key[_-]?data|` +
		`client[_-]?certificate[_-]?data|cookie|kube[_-]?config)(?i:s)?`)
	byWord := false
	for from := 0; from < len(name); from++ {
		loc := named.FindStringIndex(name[from:])
		if loc == nil {
			break
		}
		from += loc[0]
		end := from + loc[1] - loc[0]
		byWord = byWord || wordEndsBefore(name, end) || strings.EqualFold(name[end-1:end], "s") && wordEndsBefore(name, end-1)
	}
	switch place {
	case "page, member":
		if strings.HasSuffix(joined, "secretname") || strings.HasSuffix(joined, "credentialname") {
			return false // The values of this test read as the name of a secret.
		}
		return byWord || contains("secret password passwd passphrase pwd token credential kubeconfig privatekey clientkey authorization cookie")
	case "page, pair", "agent, pair", "agent, member":
		return byWord || strings.Contains(lower, "passphrase") || strings.Contains(lower, "pwd")
	case "page, text", "agent, text", "log, text":
		return regexp.MustCompile(`(?:token|password|passwd|secret|authorization|api[_-]?key|access[_-]?key|credential|signature|private[_-]?key|` +
			`client[_-]?key[_-]?data|client[_-]?certificate[_-]?data|secret[_-]?key)$`).MatchString(lower)
	}
	return byWord
}

func wordEndsBefore(name string, end int) bool {
	small := func(at int) bool { return at < len(name) && 'a' <= name[at] && name[at] <= 'z' }
	capital := func(at int) bool { return 'A' <= name[at] && name[at] <= 'Z' }
	return end == len(name) || !small(end) && (!capital(end) || !capital(end-1) || small(end+1))
}

// The words that were added only hide more: no name whose value was hidden before is readable now, in any place.
func TestNoNameThatWasHiddenIsReadableNow(t *testing.T) {
	var names []string
	for _, name := range strings.Fields(namesOfSecrets + " " + namesOfOthers + " " + namesOfSettings) {
		names = append(names, spellings(name)...)
	}
	parts := strings.Fields(`token tokens password passwd passphrase secret secrets key api access private client data certificate credential signature cookie kube config
		authorization pass pwd pat dsn creds encryption signing master auth hmac account db base id name ref count ttl policy max type value user web x y 2`)
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		words := make([]string, 1+rng.IntN(4))
		for i := range words {
			words[i] = parts[rng.IntN(len(parts))]
		}
		names = append(names, spellings(strings.ToUpper(strings.Join(words, "_")))...)
		names = append(names, strings.Join(words, "."), strings.Join(words, ""))
	}
	for place, hides := range hidersOfNames(t) {
		t.Run(place, func(t *testing.T) {
			before, now := 0, 0
			for _, name := range names {
				was, is := hiddenBefore(place, name), hides(name)
				require.True(t, is || !was, "%q was hidden and is readable", name)
				if was {
					before++
				}
				if is {
					now++
				}
			}
			require.Greater(t, before, len(names)/10)
			require.Greater(t, now, before)
		})
	}
}

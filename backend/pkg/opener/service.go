package opener

// Service is the opener as a page calls it: the one method and nothing else. An Opener is never registered as a service:
// its SetOwn would be bound, and a page could clear the list of the host's own servers.
type Service struct{ opener *Opener }

// NewService binds opener to the page.
func NewService(opener *Opener) *Service { return &Service{opener: opener} }

// OpenExternalURL opens an address in the system's browser after the host's checks: http and https only, no user information, not one of the host's own
// servers, at most 2,083 bytes (backend/pkg/opener). A refusal is the answer `{ opened: false, reason }` with the reason `scheme`, `userinfo`,
// `own-server`, `malformed` or `too-long`; the call fails only when the system's browser could not be started. Nothing here is a shell command.
func (s *Service) OpenExternalURL(address string) (Result, error) {
	return s.opener.OpenExternalURL(address)
}

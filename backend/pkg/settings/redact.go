package settings

import pkgsettings "github.com/omniviewdev/plugin-sdk/settings"

// WithoutSecretConditions returns c unchanged unless it tests a setting for which secret reports true,
// anywhere in its tree, in which case it returns nil. A condition carries the value it compares to
// (Equals, NotEquals, In), so one that names a credential would disclose it. A combinator holding one
// such leaf is dropped whole: keeping the rest would change what it means.
func WithoutSecretConditions(c *pkgsettings.Condition, secret func(id string) bool) *pkgsettings.Condition {
	if c == nil || namesSecret(c, secret) {
		return nil
	}
	return c
}

func namesSecret(c *pkgsettings.Condition, secret func(id string) bool) bool {
	if c.Setting != "" && secret(c.Setting) {
		return true
	}
	for i := range c.All {
		if namesSecret(&c.All[i], secret) {
			return true
		}
	}
	for i := range c.Any {
		if namesSecret(&c.Any[i], secret) {
			return true
		}
	}
	return false
}

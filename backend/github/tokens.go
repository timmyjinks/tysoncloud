package github

import (
	"net/http"
	"sync"
	"time"
)

const minTokenLife = 35 * time.Minute

type installationToken struct {
	value     string
	expiresAt time.Time
}

type tokenCache struct {
	mu      sync.Mutex
	tokens  map[string]installationToken
	version int
}

func (c *tokenCache) get(installationId string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	token := c.tokens[installationId]
	if time.Until(token.expiresAt) < minTokenLife {
		return ""
	}
	return token.value
}

func (c *tokenCache) currentVersion() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

func (c *tokenCache) put(installationId string, token installationToken, version int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version != c.version {
		return
	}
	for id, cached := range c.tokens {
		if time.Until(cached.expiresAt) < minTokenLife {
			delete(c.tokens, id)
		}
	}
	if c.tokens == nil {
		c.tokens = map[string]installationToken{}
	}
	c.tokens[installationId] = token
}

func (c *tokenCache) forgetInstallation(installationId string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
	delete(c.tokens, installationId)
}

func (c *tokenCache) forgetToken(value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, token := range c.tokens {
		if token.value == value {
			delete(c.tokens, id)
		}
	}
}

func (c *tokenCache) checkRejected(value string, status int) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		c.forgetToken(value)
	}
}

func (s *Service) ForgetInstallationToken(installationId string) {
	s.tokens.forgetInstallation(installationId)
}

package settings

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
)

const (
	// KeyPrefix starts every key of an app's backends.
	KeyPrefix = "crate_sk_"
	// MaxKeys bounds the keys of an app.
	MaxKeys = 20
)

// Digest returns what is kept of a key: its SHA-256, in hex. A key is random
// and long, so that nobody finds it from that.
func Digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// CreateKey makes a key for the backends of an app. The key itself is in the
// answer, and nowhere after.
type CreateKey struct{ App, Name string }

// NewKey is a key that was just made.
type NewKey struct {
	Key
	Secret string
}

// Validate checks the name.
func (c CreateKey) Validate() error {
	if strings.TrimSpace(c.Name) == "" || utf8.RuneCountInString(c.Name) > 64 || !utf8.ValidString(c.Name) || strings.ContainsFunc(c.Name, func(r rune) bool { return r < ' ' }) {
		return file.Invalid("name", "Give the key a name of up to 64 characters, such as what uses it.")
	}
	return nil
}

type createKey struct{ s *Service }

func (h createKey) Handle(ctx context.Context, c CreateKey) (NewKey, error) {
	if _, _, err := h.s.change(ctx, c.App); err != nil {
		return NewKey{}, err
	}
	secret := KeyPrefix + rand.Text() + rand.Text()
	k, err := h.s.AddKey(ctx, c.App, strings.TrimSpace(c.Name), secret)
	return NewKey{Key: k, Secret: secret}, err
}

// AddKey stores what is kept of a key, in the transaction of ctx.
func (s *Service) AddKey(ctx context.Context, app, name, secret string) (Key, error) {
	keys, err := s.Store.Keys(ctx, app)
	if err != nil {
		return Key{}, err
	}
	if len(keys) >= MaxKeys {
		return Key{}, file.Invalid("name", "The app has 20 keys already. Revoke one that is no longer used.")
	}
	k := Key{
		ID: uuid.NewV7().String(), App: app, Name: name, Digest: Digest(secret), Hint: stored.Hint(secret),
		CreateTime: s.now(), CreatedBy: wake.OriginFrom(ctx).Actor.ID,
	}
	if err := s.Store.AddKey(ctx, k); err != nil {
		return Key{}, err
	}
	return k, s.record(ctx, app, actionCreateKey, ofKey, k.ID, map[string]any{"name": k.Name})
}

// CreateKey makes a key.
func (s *Service) CreateKey(ctx context.Context, c CreateKey) (NewKey, error) {
	return changed(ctx, s, s.useCases().createKey, c)
}

// RevokeKey deletes a key, with which nobody can call crate from then on.
type RevokeKey struct{ App, ID string }

type revokeKey struct{ s *Service }

func (h revokeKey) Handle(ctx context.Context, c RevokeKey) (struct{}, error) {
	if _, _, err := h.s.change(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	k, err := h.s.Store.DeleteKey(ctx, c.App, c.ID)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.App, actionRevokeKey, ofKey, k.ID, map[string]any{"name": k.Name})
}

// RevokeKey deletes a key.
func (s *Service) RevokeKey(ctx context.Context, app, id string) error {
	_, err := changed(ctx, s, s.useCases().revokeKey, RevokeKey{App: app, ID: id})
	return err
}

// Keys lists the keys of an app, the oldest first.
func (s *Service) Keys(ctx context.Context, app string) ([]Key, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return nil, err
	}
	return s.Store.Keys(ctx, app)
}

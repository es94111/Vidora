package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// API credentials for programmatic clients (migration v71): personal API
// tokens, OAuth 2.1 access tokens and OAuth refresh tokens share one table.
// Only the SHA-256 of a credential is stored — the raw value never reaches
// the database — and every row carries its own absolute expiry.
const (
	APITokenKindPersonal = "pat"
	APITokenKindAccess   = "oauth_access"
	APITokenKindRefresh  = "oauth_refresh"
)

// APIToken is one stored credential row.
type APIToken struct {
	ID              string
	Owner           string
	Kind            string
	Name            string
	TokenHash       string
	TokenHint       string
	Scopes          string
	ClientID        string
	FamilyID        string
	Resource        string
	CreatedAt       string
	ExpiresAt       string
	FamilyExpiresAt string
	LastUsedAt      string
	RotatedAt       string
	RevokedAt       string
}

const apiTokenColumns = "id, owner, kind, name, token_hash, token_hint, scopes, client_id, family_id, " +
	"resource, created_at, expires_at, family_expires_at, last_used_at, rotated_at, revoked_at"

func scanAPIToken(scan func(...any) error) (APIToken, error) {
	var row APIToken
	err := scan(&row.ID, &row.Owner, &row.Kind, &row.Name, &row.TokenHash, &row.TokenHint, &row.Scopes,
		&row.ClientID, &row.FamilyID, &row.Resource, &row.CreatedAt, &row.ExpiresAt, &row.FamilyExpiresAt,
		&row.LastUsedAt, &row.RotatedAt, &row.RevokedAt)
	return row, err
}

// InsertAPIToken stores one credential. The caller supplies every field; an
// empty id is replaced with a fresh UUID.
func (s *Store) InsertAPIToken(ctx context.Context, row APIToken) (APIToken, error) {
	if strings.TrimSpace(row.TokenHash) == "" || strings.TrimSpace(row.Owner) == "" || row.ExpiresAt == "" {
		return APIToken{}, validationf("API 權杖資料不完整。")
	}
	if row.ID == "" {
		row.ID = newUUID()
	}
	if row.CreatedAt == "" {
		row.CreatedAt = s.timestamp()
	}
	row.Owner = strings.ToLower(strings.TrimSpace(row.Owner))
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO api_tokens ("+apiTokenColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		row.ID, row.Owner, row.Kind, row.Name, row.TokenHash, row.TokenHint, row.Scopes, row.ClientID,
		row.FamilyID, row.Resource, row.CreatedAt, row.ExpiresAt, row.FamilyExpiresAt, row.LastUsedAt,
		row.RotatedAt, row.RevokedAt)
	if err != nil {
		return APIToken{}, err
	}
	return row, nil
}

// InsertAPITokenCapped inserts a credential only while the owner holds fewer
// than limit live credentials of that kind. The count and the insert share one
// write transaction (a single SQLite connection, or the Postgres transaction
// lock), so parallel requests cannot pass the cap together. ok=false means the
// cap was reached and nothing was written.
func (s *Store) InsertAPITokenCapped(ctx context.Context, row APIToken, limit int, now time.Time) (APIToken, bool, error) {
	if strings.TrimSpace(row.TokenHash) == "" || strings.TrimSpace(row.Owner) == "" || row.ExpiresAt == "" {
		return APIToken{}, false, validationf("API 權杖資料不完整。")
	}
	if row.ID == "" {
		row.ID = newUUID()
	}
	if row.CreatedAt == "" {
		row.CreatedAt = s.timestamp()
	}
	row.Owner = strings.ToLower(strings.TrimSpace(row.Owner))
	ok := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM api_tokens WHERE owner = ? AND kind = ? AND revoked_at = '' AND expires_at > ?",
			row.Owner, row.Kind, FormatTimestamp(now)).Scan(&count); err != nil {
			return err
		}
		if count >= limit {
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO api_tokens ("+apiTokenColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			row.ID, row.Owner, row.Kind, row.Name, row.TokenHash, row.TokenHint, row.Scopes, row.ClientID,
			row.FamilyID, row.Resource, row.CreatedAt, row.ExpiresAt, row.FamilyExpiresAt, row.LastUsedAt,
			row.RotatedAt, row.RevokedAt); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return APIToken{}, false, err
	}
	return row, true, nil
}

// PairOutcome says what InsertOAuthTokenPair did.
type PairOutcome int

const (
	// PairStored means the new pair was written (and the parent rotated).
	PairStored PairOutcome = iota
	// PairRevoked means the grant or the account was revoked: nothing written.
	PairRevoked
	// PairReplayed means the parent refresh token was already rotated: a
	// second use of it, which the caller treats as theft.
	PairReplayed
)

// InsertOAuthTokenPair stores a newly issued OAuth access and refresh token in
// one write transaction, but only while the grant is still alive: the parent
// refresh row (parentID, empty for a code exchange) must not be revoked, and
// the account must not have been signed out everywhere at or after chainStart
// (a timestamp: when the code was issued, or when the parent was), and for a
// code exchange the user must not have revoked this client's grant since the
// code was issued. The parent
// is rotated in the same transaction, so a revoke that lands mid-refresh cannot
// be undone by the new pair, and a refresh that fails (dropped connection,
// database error) leaves the parent usable instead of looking like a replay.
func (s *Store) InsertOAuthTokenPair(ctx context.Context, access, refresh APIToken, parentID, chainStart string, now time.Time) (PairOutcome, error) {
	outcome := PairRevoked
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if parentID != "" {
			var revokedAt, rotatedAt string
			err := tx.QueryRowContext(ctx, "SELECT revoked_at, rotated_at FROM api_tokens WHERE id = ?",
				parentID).Scan(&revokedAt, &rotatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if revokedAt != "" {
				return nil
			}
			if rotatedAt != "" {
				outcome = PairReplayed
				return nil
			}
		}
		if revoked, err := credentialRevokedBy(ctx, tx, access.Owner, chainStart); err != nil {
			return err
		} else if revoked {
			return nil
		}
		if parentID == "" {
			// A code exchange: refuse it if the user revoked this client's
			// grant after the code was issued (within the code's lifetime).
			var revokedAt string
			err := tx.QueryRowContext(ctx,
				"SELECT payload FROM auth_ephemeral WHERE key = ? AND kind = ? AND expires_at > ?",
				oauthGrantRevokeKey(access.Owner, access.ClientID), oauthGrantRevokeKind, FormatTimestamp(now)).Scan(&revokedAt)
			if err == nil && revokedAt >= chainStart {
				return nil
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var marked int
			if err := tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM auth_ephemeral WHERE key = ? AND kind = ? AND expires_at > ?",
				access.FamilyID, oauthFamilyRevokeKind, FormatTimestamp(now)).Scan(&marked); err != nil {
				return err
			}
			if marked > 0 {
				return nil
			}
		}
		if parentID != "" {
			stamp := FormatTimestamp(now)
			result, err := tx.ExecContext(ctx,
				"UPDATE api_tokens SET rotated_at = ? WHERE id = ? AND kind = ? AND rotated_at = '' AND revoked_at = '' "+
					"AND expires_at > ?", stamp, parentID, APITokenKindRefresh, stamp)
			if err != nil {
				return err
			}
			if affected, err := result.RowsAffected(); err != nil {
				return err
			} else if affected != 1 {
				outcome = PairRevoked
				return nil
			}
		}
		for _, row := range []APIToken{access, refresh} {
			if strings.TrimSpace(row.TokenHash) == "" || strings.TrimSpace(row.Owner) == "" || row.ExpiresAt == "" {
				return validationf("API 權杖資料不完整。")
			}
			if row.ID == "" {
				row.ID = newUUID()
			}
			if row.CreatedAt == "" {
				row.CreatedAt = s.timestamp()
			}
			row.Owner = strings.ToLower(strings.TrimSpace(row.Owner))
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO api_tokens ("+apiTokenColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				row.ID, row.Owner, row.Kind, row.Name, row.TokenHash, row.TokenHint, row.Scopes, row.ClientID,
				row.FamilyID, row.Resource, row.CreatedAt, row.ExpiresAt, row.FamilyExpiresAt, row.LastUsedAt,
				row.RotatedAt, row.RevokedAt); err != nil {
				return err
			}
		}
		outcome = PairStored
		return nil
	})
	if err != nil {
		return PairRevoked, err
	}
	return outcome, nil
}

// TouchOAuthFamily records a use of an OAuth grant on its live refresh row,
// which outlives the hourly access tokens, so the grant list can show when the
// tool last used it.
func (s *Store) TouchOAuthFamily(ctx context.Context, family string, at time.Time) error {
	if strings.TrimSpace(family) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		"UPDATE api_tokens SET last_used_at = ? WHERE family_id = ? AND kind = ? AND revoked_at = '' AND rotated_at = ''",
		FormatTimestamp(at), family, APITokenKindRefresh)
	return err
}

// APITokenByHash looks a credential up by its digest. found=false covers an
// unknown digest; revocation and expiry are the caller's to judge.
func (s *Store) APITokenByHash(ctx context.Context, hash string) (APIToken, bool, error) {
	row, err := scanAPIToken(s.db.QueryRowContext(ctx,
		"SELECT "+apiTokenColumns+" FROM api_tokens WHERE token_hash = ?", hash).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return APIToken{}, false, nil
	}
	if err != nil {
		return APIToken{}, false, err
	}
	return row, true, nil
}

// ListAPITokens returns one owner's live (unrevoked, unexpired) credentials of
// one kind, newest first.
func (s *Store) ListAPITokens(ctx context.Context, owner, kind string, now time.Time) ([]APIToken, error) {
	rows := []APIToken{}
	err := s.query(ctx,
		"SELECT "+apiTokenColumns+" FROM api_tokens WHERE owner = ? AND kind = ? AND revoked_at = '' "+
			"AND expires_at > ? ORDER BY created_at DESC, id",
		[]any{strings.ToLower(strings.TrimSpace(owner)), kind, FormatTimestamp(now)},
		func(result *sql.Rows) error {
			row, err := scanAPIToken(result.Scan)
			if err != nil {
				return err
			}
			rows = append(rows, row)
			return nil
		})
	return rows, err
}

// CountLiveAPITokens counts one owner's live credentials of one kind.
func (s *Store) CountLiveAPITokens(ctx context.Context, owner, kind string, now time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM api_tokens WHERE owner = ? AND kind = ? AND revoked_at = '' AND expires_at > ?",
		strings.ToLower(strings.TrimSpace(owner)), kind, FormatTimestamp(now)).Scan(&count)
	return count, err
}

// RevokeAPIToken revokes one of the owner's credentials. ok=false means no live
// row with that id belongs to the owner, so one account can never revoke (or
// probe) another account's credentials.
func (s *Store) RevokeAPIToken(ctx context.Context, owner, kind, id string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		"UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND owner = ? AND kind = ? AND revoked_at = ''",
		s.timestamp(), id, strings.ToLower(strings.TrimSpace(owner)), kind)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// RevokeOwnerAPITokensTx revokes every live API credential of one account:
// personal keys, OAuth access tokens and OAuth refresh tokens. Account-wide
// sign-out, the console's "revoke sessions" and disabling an account call it
// inside their own transaction, so a stolen key cannot outlive the response
// to a compromise.
func RevokeOwnerAPITokensTx(ctx context.Context, tx *sql.Tx, owner, at string) error {
	_, err := tx.ExecContext(ctx,
		"UPDATE api_tokens SET revoked_at = ? WHERE owner = ? AND revoked_at = ''",
		at, strings.ToLower(strings.TrimSpace(owner)))
	return err
}

// RevokeAPITokenFamily revokes every credential of one OAuth grant (its access
// and refresh tokens).
func (s *Store) RevokeAPITokenFamily(ctx context.Context, family string) error {
	if strings.TrimSpace(family) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		"UPDATE api_tokens SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''", s.timestamp(), family)
	return err
}

// oauthFamilyRevokeKind marks, in auth_ephemeral, a grant family revoked
// before its first tokens were stored (a reused authorization code racing the
// first exchange), so the pending exchange cannot store them afterwards.
const oauthFamilyRevokeKind = "oauth_family_revoked"

// RevokeOAuthFamilyAhead revokes a family's tokens and remembers the revoke
// until the given time, so a code exchange still in flight for that family
// cannot store a live pair later.
func (s *Store) RevokeOAuthFamilyAhead(ctx context.Context, family string, until time.Time) error {
	if strings.TrimSpace(family) == "" {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO auth_ephemeral (key, kind, payload, expires_at) VALUES (?, ?, '', ?) "+
				"ON CONFLICT (key, kind) DO UPDATE SET expires_at = excluded.expires_at",
			family, oauthFamilyRevokeKind, FormatTimestamp(until)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE api_tokens SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''", s.timestamp(), family)
		return err
	})
}

// oauthGrantRevokeKind marks, in auth_ephemeral, when an owner last revoked
// one client's grant; oauthGrantRevokeMemory outlasts any authorization code.
const (
	oauthGrantRevokeKind   = "oauth_grant_revoked"
	oauthGrantRevokeMemory = 10 * time.Minute
)

func oauthGrantRevokeKey(owner, clientID string) string {
	return strings.ToLower(strings.TrimSpace(owner)) + "\n" + clientID
}

// RevokeOAuthGrants revokes every live OAuth credential the owner granted to
// one client. It reports how many listed grants (live refresh rows) it ended;
// 0 means there was none and nothing was changed.
func (s *Store) RevokeOAuthGrants(ctx context.Context, owner, clientID string) (int, error) {
	owner = strings.ToLower(strings.TrimSpace(owner))
	now := s.timestamp()
	grants := 0
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// Count what the grant list shows (live, unrotated refresh rows), so a
		// grant that is no longer listed answers "not found".
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM api_tokens WHERE owner = ? AND client_id = ? AND kind = ? AND revoked_at = '' "+
				"AND rotated_at = '' AND expires_at > ?", owner, clientID, APITokenKindRefresh, now).Scan(&grants); err != nil {
			return err
		}
		// Remember the revocation for longer than an authorization code
		// lives, so a code issued before it cannot bring the grant back.
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO auth_ephemeral (key, kind, payload, expires_at) VALUES (?, ?, ?, ?) "+
				"ON CONFLICT (key, kind) DO UPDATE SET payload = excluded.payload, expires_at = excluded.expires_at",
			oauthGrantRevokeKey(owner, clientID), oauthGrantRevokeKind, now,
			FormatTimestamp(s.now().Add(oauthGrantRevokeMemory))); err != nil {
			return err
		}
		if grants == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE api_tokens SET revoked_at = ? WHERE owner = ? AND client_id = ? AND kind IN (?, ?) AND revoked_at = '' "+
				"AND expires_at > ?", now, owner, clientID, APITokenKindAccess, APITokenKindRefresh, now)
		return err
	})
	return grants, err
}

// ConsumeRefreshToken marks a live refresh token as rotated. Exactly one
// concurrent caller wins; ok=false means it was already rotated, revoked or
// expired, which the caller treats as possible replay.
func (s *Store) ConsumeRefreshToken(ctx context.Context, id string, now time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		"UPDATE api_tokens SET rotated_at = ? WHERE id = ? AND kind = ? AND rotated_at = '' AND revoked_at = '' "+
			"AND expires_at > ?",
		FormatTimestamp(now), id, APITokenKindRefresh, FormatTimestamp(now))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// TouchAPIToken records the last use of a credential.
func (s *Store) TouchAPIToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE api_tokens SET last_used_at = ? WHERE id = ?", FormatTimestamp(at), id)
	return err
}

// PruneAPITokens deletes credentials that expired before the cutoff.
func (s *Store) PruneAPITokens(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM api_tokens WHERE expires_at < ?", FormatTimestamp(before))
	return err
}

// OAuthGrant summarises the live OAuth access one owner gave one client.
type OAuthGrant struct {
	ClientID   string
	ClientName string
	Scopes     string
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
}

// ListOAuthGrants lists, per client, the owner's live refresh-token grants,
// combining several grants to one client (all scopes, latest expiry).
// created_at is when the user approved the grant (the family's first row) and
// last_used_at the latest use of any of its tokens, not the last rotation.
func (s *Store) ListOAuthGrants(ctx context.Context, owner string, now time.Time) ([]OAuthGrant, error) {
	grants := []OAuthGrant{}
	byClient := map[string]int{}
	err := s.query(ctx,
		"SELECT t.client_id, COALESCE(c.client_name, ''), t.scopes, "+
			"COALESCE((SELECT MIN(f.created_at) FROM api_tokens f WHERE f.family_id = t.family_id AND f.family_id <> ''), t.created_at), "+
			"COALESCE((SELECT MAX(f.last_used_at) FROM api_tokens f WHERE f.family_id = t.family_id AND f.family_id <> ''), t.last_used_at), "+
			"t.family_expires_at "+
			"FROM api_tokens t LEFT JOIN oauth_clients c ON c.client_id = t.client_id "+
			"WHERE t.owner = ? AND t.kind = ? AND t.revoked_at = '' AND t.rotated_at = '' AND t.expires_at > ? "+
			"ORDER BY t.created_at DESC, t.id",
		[]any{strings.ToLower(strings.TrimSpace(owner)), APITokenKindRefresh, FormatTimestamp(now)},
		func(result *sql.Rows) error {
			var grant OAuthGrant
			if err := result.Scan(&grant.ClientID, &grant.ClientName, &grant.Scopes, &grant.CreatedAt,
				&grant.LastUsedAt, &grant.ExpiresAt); err != nil {
				return err
			}
			if at, seen := byClient[grant.ClientID]; seen {
				// One client can hold several live grants (approved twice):
				// show their combined reach so no access is hidden.
				merged := &grants[at]
				scopes := strings.Fields(merged.Scopes)
				for _, scope := range strings.Fields(grant.Scopes) {
					if !slices.Contains(scopes, scope) {
						scopes = append(scopes, scope)
					}
				}
				merged.Scopes = strings.Join(scopes, " ")
				if grant.CreatedAt < merged.CreatedAt {
					merged.CreatedAt = grant.CreatedAt
				}
				if grant.LastUsedAt > merged.LastUsedAt {
					merged.LastUsedAt = grant.LastUsedAt
				}
				if grant.ExpiresAt > merged.ExpiresAt {
					merged.ExpiresAt = grant.ExpiresAt
				}
				return nil
			}
			byClient[grant.ClientID] = len(grants)
			grants = append(grants, grant)
			return nil
		})
	return grants, err
}

// OAuthClient is one dynamically registered public client.
type OAuthClient struct {
	ClientID     string
	ClientName   string
	RedirectURIs string
	CreatedAt    string
	LastUsedAt   string
}

// InsertOAuthClient registers one client.
func (s *Store) InsertOAuthClient(ctx context.Context, client OAuthClient) error {
	if client.CreatedAt == "" {
		client.CreatedAt = s.timestamp()
	}
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO oauth_clients (client_id, client_name, redirect_uris, created_at, last_used_at) VALUES (?, ?, ?, ?, ?)",
		client.ClientID, client.ClientName, client.RedirectURIs, client.CreatedAt, client.LastUsedAt)
	return err
}

// InsertOAuthClientCapped registers one client unless limit clients already
// exist; the count and the insert share one write transaction, so concurrent
// registrations cannot all pass the check. ok=false means the cap was reached.
//
// When the table is full, the oldest registration that never completed an
// authorization and was made before evictBefore gives way, so anonymous
// registrations cannot hold the table full and lock every new tool out.
func (s *Store) InsertOAuthClientCapped(ctx context.Context, client OAuthClient, limit int, evictBefore time.Time) (bool, error) {
	if client.CreatedAt == "" {
		client.CreatedAt = s.timestamp()
	}
	ok := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM oauth_clients").Scan(&count); err != nil {
			return err
		}
		if count > limit {
			return nil
		}
		if count == limit {
			result, err := tx.ExecContext(ctx,
				"DELETE FROM oauth_clients WHERE client_id = (SELECT c.client_id FROM oauth_clients c "+
					"WHERE c.last_used_at = '' AND c.created_at < ? AND NOT EXISTS ("+
					"SELECT 1 FROM api_tokens t WHERE t.client_id = c.client_id) "+
					"ORDER BY c.created_at, c.client_id LIMIT 1)",
				FormatTimestamp(evictBefore))
			if err != nil {
				return err
			}
			if gone, err := result.RowsAffected(); err != nil || gone == 0 {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO oauth_clients (client_id, client_name, redirect_uris, created_at, last_used_at) VALUES (?, ?, ?, ?, ?)",
			client.ClientID, client.ClientName, client.RedirectURIs, client.CreatedAt, client.LastUsedAt); err != nil {
			return err
		}
		ok = true
		return nil
	})
	return ok, err
}

// OAuthClientByID loads one registered client.
func (s *Store) OAuthClientByID(ctx context.Context, id string) (OAuthClient, bool, error) {
	var client OAuthClient
	err := s.db.QueryRowContext(ctx,
		"SELECT client_id, client_name, redirect_uris, created_at, last_used_at FROM oauth_clients WHERE client_id = ?",
		id).Scan(&client.ClientID, &client.ClientName, &client.RedirectURIs, &client.CreatedAt, &client.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClient{}, false, nil
	}
	if err != nil {
		return OAuthClient{}, false, err
	}
	return client, true, nil
}

// CountOAuthClients counts registered clients (the registration cap).
func (s *Store) CountOAuthClients(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM oauth_clients").Scan(&count)
	return count, err
}

// PruneOAuthClients deletes clients that are idle since the cutoff and hold no
// live credential: registrations that never completed an authorization, and
// clients whose grants were all revoked or expired. Neither pins the cap.
func (s *Store) PruneOAuthClients(ctx context.Context, unusedBefore, usedBefore, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM oauth_clients WHERE ((last_used_at = '' AND created_at < ?) OR "+
			"(last_used_at <> '' AND last_used_at < ?)) AND NOT EXISTS ("+
			"SELECT 1 FROM api_tokens t WHERE t.client_id = oauth_clients.client_id "+
			"AND t.revoked_at = '' AND t.expires_at > ?)",
		FormatTimestamp(unusedBefore), FormatTimestamp(usedBefore), FormatTimestamp(now))
	return err
}

// MarkOAuthClientUsed records a completed authorization for a client.
func (s *Store) MarkOAuthClientUsed(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE oauth_clients SET last_used_at = ? WHERE client_id = ?", FormatTimestamp(at), id)
	return err
}

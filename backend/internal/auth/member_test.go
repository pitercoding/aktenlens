package auth_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

func newMember(email string, role tenant.Role) auth.AddMemberInput {
	return auth.AddMemberInput{Email: email, Password: validPassword, Role: string(role)}
}

// fillTenant adds rows directly until the tenant has total members. Going
// through AddMember would hash 50 passwords and make the test slow.
func fillTenant(t *testing.T, pool *pgxpool.Pool, tenantID uuid.UUID, total int) {
	t.Helper()

	// The tenant already has its owner, so total-1 rows are added.
	for i := 1; i < total; i++ {
		_, err := pool.Exec(context.Background(), `
			WITH u AS (
				INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id
			)
			INSERT INTO memberships (user_id, tenant_id, role)
			SELECT id, $2, 'member' FROM u`,
			fmt.Sprintf("filler%d@example.com", i), tenantID)
		if err != nil {
			t.Fatalf("add filler member %d: %v", i, err)
		}
	}
}

func TestAddMember(t *testing.T) {
	ctx := context.Background()

	t.Run("the new member can sign in and belongs to the same tenant", func(t *testing.T) {
		svc, _, pool := newTestService(t)
		owner := register(t, svc, "alice@example.com")

		added, err := svc.AddMember(ctx, owner, newMember("  Carol@Example.com ", tenant.RoleMember))
		if err != nil {
			t.Fatalf("add member: %v", err)
		}
		if added.Email != "carol@example.com" || added.Role != tenant.RoleMember || added.JoinedAt.IsZero() {
			t.Fatalf("unexpected member: %+v", added)
		}

		account, err := svc.Authenticate(ctx, login(t, svc, "carol@example.com").Token)
		if err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		if account.TenantID != owner.TenantID || account.Role != tenant.RoleMember {
			t.Fatalf("unexpected account: %+v", account)
		}
		if n := countRows(t, pool, "tenants"); n != 1 {
			t.Fatalf("expected no new tenant, got %d tenants", n)
		}
	})

	t.Run("writes an audit entry with ids only", func(t *testing.T) {
		svc, _, pool := newTestService(t)
		owner := register(t, svc, "alice@example.com")

		added, err := svc.AddMember(ctx, owner, newMember("carol@example.com", tenant.RoleMember))
		if err != nil {
			t.Fatalf("add member: %v", err)
		}

		var tenantID, userID, targetID uuid.UUID
		err = pool.QueryRow(ctx,
			`SELECT tenant_id, user_id, target_id FROM audit_log WHERE action = 'member.add'`,
		).Scan(&tenantID, &userID, &targetID)
		if err != nil {
			t.Fatalf("read audit entry: %v", err)
		}
		if tenantID != owner.TenantID || userID != owner.UserID || targetID != added.UserID {
			t.Fatalf("wrong audit entry: tenant %s user %s target %s", tenantID, userID, targetID)
		}
	})

	t.Run("who can add whom", func(t *testing.T) {
		tests := []struct {
			actor, added tenant.Role
			allowed      bool
		}{
			{tenant.RoleOwner, tenant.RoleAdmin, true},
			{tenant.RoleOwner, tenant.RoleMember, true},
			{tenant.RoleAdmin, tenant.RoleMember, true},
			{tenant.RoleAdmin, tenant.RoleAdmin, false},
			{tenant.RoleMember, tenant.RoleMember, false},
		}

		svc, _, _ := newTestService(t)
		owner := register(t, svc, "alice@example.com")

		for i, tt := range tests {
			actor := owner
			actor.Role = tt.actor
			email := fmt.Sprintf("user%d@example.com", i)

			_, err := svc.AddMember(ctx, actor, newMember(email, tt.added))

			if tt.allowed && err != nil {
				t.Fatalf("%s adding %s: unexpected error %v", tt.actor, tt.added, err)
			}
			if !tt.allowed && !errors.Is(err, auth.ErrRoleNotAllowed) {
				t.Fatalf("%s adding %s: expected ErrRoleNotAllowed, got %v", tt.actor, tt.added, err)
			}
		}
	})

	t.Run("rejects invalid input, naming each field", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		owner := register(t, svc, "alice@example.com")

		tests := []struct {
			name  string
			in    auth.AddMemberInput
			field string
		}{
			{"bad e-mail", auth.AddMemberInput{Email: "nope", Password: validPassword, Role: "member"}, "email"},
			{"short password", auth.AddMemberInput{Email: "c@example.com", Password: "short", Role: "member"}, "password"},
			{"second owner", newMember("c@example.com", tenant.RoleOwner), "role"},
			{"unknown role", auth.AddMemberInput{Email: "c@example.com", Password: validPassword, Role: "root"}, "role"},
			{"no role", auth.AddMemberInput{Email: "c@example.com", Password: validPassword}, "role"},
		}

		for _, tt := range tests {
			_, err := svc.AddMember(ctx, owner, tt.in)

			var validationErr *auth.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("%s: expected a validation error, got %v", tt.name, err)
			}
			if _, ok := validationErr.Fields[tt.field]; !ok {
				t.Fatalf("%s: expected field %q in %v", tt.name, tt.field, validationErr.Fields)
			}
		}
	})

	t.Run("an e-mail used in any tenant is refused", func(t *testing.T) {
		svc, _, pool := newTestService(t)
		owner := register(t, svc, "alice@example.com")
		register(t, svc, "bob@example.com") // another tenant

		_, err := svc.AddMember(ctx, owner, newMember("bob@example.com", tenant.RoleMember))

		if !errors.Is(err, auth.ErrEmailTaken) {
			t.Fatalf("expected ErrEmailTaken, got %v", err)
		}
		// Bob must still belong only to his own tenant.
		if n := countRows(t, pool, "memberships"); n != 2 {
			t.Fatalf("expected 2 memberships, got %d", n)
		}
	})

	t.Run("a tenant holds at most MaxMembers", func(t *testing.T) {
		svc, _, pool := newTestService(t)
		owner := register(t, svc, "alice@example.com")
		fillTenant(t, pool, owner.TenantID, auth.MaxMembers-1)

		if _, err := svc.AddMember(ctx, owner, newMember("last@example.com", tenant.RoleMember)); err != nil {
			t.Fatalf("the last free place: %v", err)
		}

		_, err := svc.AddMember(ctx, owner, newMember("extra@example.com", tenant.RoleMember))

		if !errors.Is(err, auth.ErrMemberLimit) {
			t.Fatalf("expected ErrMemberLimit, got %v", err)
		}
		if n := countRows(t, pool, "users"); n != auth.MaxMembers {
			t.Fatalf("expected %d users (no orphan), got %d", auth.MaxMembers, n)
		}
	})

	t.Run("two requests at once cannot pass the limit", func(t *testing.T) {
		svc, _, pool := newTestService(t)
		owner := register(t, svc, "alice@example.com")
		fillTenant(t, pool, owner.TenantID, auth.MaxMembers-1)

		results := make(chan error, 2)
		for _, email := range []string{"one@example.com", "two@example.com"} {
			go func() {
				_, err := svc.AddMember(ctx, owner, newMember(email, tenant.RoleMember))
				results <- err
			}()
		}

		added, refused := 0, 0
		for range 2 {
			switch err := <-results; {
			case err == nil:
				added++
			case errors.Is(err, auth.ErrMemberLimit):
				refused++
			default:
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if added != 1 || refused != 1 {
			t.Fatalf("expected 1 added and 1 refused, got %d and %d", added, refused)
		}
	})
}

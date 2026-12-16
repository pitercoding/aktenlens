package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// insertAudit inserts one audit entry. A nil userID or targetID is stored as NULL.
func insertAudit(pool *pgxpool.Pool, tenantID string, userID *string, action string, targetID *string) error {
	_, err := pool.Exec(context.Background(),
		`INSERT INTO audit_log (tenant_id, user_id, action, target_id)
		 VALUES ($1, $2, $3, $4)`,
		tenantID, userID, action, targetID)

	return err
}

func TestAuditLogSchema(t *testing.T) {
	ctx := context.Background()

	newTenantAndUser := func(t *testing.T) (*pgxpool.Pool, string, string) {
		t.Helper()

		pool := testdb.NewPool(t)

		return pool, insertTenant(t, pool), insertUser(t, pool, "alice@example.com")
	}

	t.Run("a complete entry is accepted and gets a timestamp", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		target := uuid.NewString()

		if err := insertAudit(pool, tenantID, &userID, "document.upload", &target); err != nil {
			t.Fatalf("insert: %v", err)
		}

		var hasTime bool
		err := pool.QueryRow(ctx, `SELECT created_at IS NOT NULL FROM audit_log`).Scan(&hasTime)
		if err != nil || !hasTime {
			t.Fatalf("expected created_at to be filled, got %v (err %v)", hasTime, err)
		}
	})

	// System actions (for example, a worker) have no user, and some actions
	// have no target.
	t.Run("user and target are optional", func(t *testing.T) {
		pool, tenantID, _ := newTenantAndUser(t)

		if err := insertAudit(pool, tenantID, nil, "document.delete", nil); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	t.Run("action must look like resource.verb", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		bad := []string{
			"",
			"document",
			"Document.upload",
			" document.upload",
			"document.upload.extra",
			"document.upload; DROP TABLE users",
			strings.Repeat("a", 40) + "." + strings.Repeat("b", 40), // longer than 64
		}
		for _, action := range bad {
			requireSQLState(t, insertAudit(pool, tenantID, &userID, action, nil), checkViolation)
		}

		for _, action := range []string{"document.upload", "document.delete", "member.role_change"} {
			if err := insertAudit(pool, tenantID, &userID, action, nil); err != nil {
				t.Fatalf("action %q should be accepted: %v", action, err)
			}
		}
	})

	t.Run("the tenant must exist", func(t *testing.T) {
		pool, _, userID := newTenantAndUser(t)

		err := insertAudit(pool, uuid.NewString(), &userID, "document.upload", nil)

		requireSQLState(t, err, foreignKeyViolation)
	})

	t.Run("deleting a tenant deletes its entries", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		if err := insertAudit(pool, tenantID, &userID, "document.upload", nil); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenantID); err != nil {
			t.Fatalf("delete tenant: %v", err)
		}

		if n := countRows(t, pool, "audit_log"); n != 0 {
			t.Fatalf("expected 0 entries, got %d", n)
		}
	})

	// The history must not block (or disappear with) the deletion of an account.
	t.Run("deleting a user keeps the entries and clears the user", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		if err := insertAudit(pool, tenantID, &userID, "document.upload", nil); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Fatalf("delete user: %v", err)
		}

		var userIsNull bool
		err := pool.QueryRow(ctx, `SELECT user_id IS NULL FROM audit_log`).Scan(&userIsNull)
		if err != nil {
			t.Fatalf("the entry must survive: %v", err)
		}
		if !userIsNull {
			t.Fatal("expected user_id to be cleared")
		}
	})

	// "document.delete" must be able to describe a document that no longer exists.
	t.Run("an entry outlives the document it points to", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		doc := validDoc(tenantID, userID)

		if err := insertDoc(pool, doc); err != nil {
			t.Fatalf("insert document: %v", err)
		}
		if err := insertAudit(pool, tenantID, &userID, "document.delete", &doc.ID); err != nil {
			t.Fatalf("insert audit entry: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM documents WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		if n := countRows(t, pool, "audit_log"); n != 1 {
			t.Fatalf("expected the entry to remain, got %d", n)
		}
	})
}

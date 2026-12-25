package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// MaxMembers is how many people one tenant may have. Sign-up is open, so
// without a cap one account could fill the database with users.
const MaxMembers = 50

// actionMemberAdded is the audit log action of a new member.
const actionMemberAdded = "member.add"

var (
	// ErrRoleNotAllowed means the caller may not give this role.
	ErrRoleNotAllowed = errors.New("auth: role not allowed")
	// ErrMemberLimit means the tenant already has MaxMembers members.
	ErrMemberLimit = errors.New("auth: member limit reached")
)

// AddMemberInput is what the "add member" form sends. There is no tenant here
// on purpose: the new person always joins the tenant of whoever adds them.
type AddMemberInput struct {
	Email    string
	Password string
	Role     string
}

// Member is a person of a tenant. It deliberately has no password hash.
type Member struct {
	UserID   uuid.UUID
	Email    string
	Role     tenant.Role
	JoinedAt time.Time
}

// AddMember creates a user with an initial password inside the tenant of
// actor. An owner may add admins and members, an admin only members, and
// nobody adds a second owner. The rule is checked here as well as in the HTTP
// middleware, so another caller of the service cannot skip it.
func (s *Service) AddMember(ctx context.Context, actor Account, in AddMemberInput) (Member, error) {
	if !actor.Role.AtLeast(tenant.RoleAdmin) {
		return Member{}, ErrRoleNotAllowed
	}

	in.Email = normalizeEmail(in.Email)

	role, err := validateAddMember(in)
	if err != nil {
		return Member{}, err
	}

	if role == tenant.RoleAdmin && !actor.Role.AtLeast(tenant.RoleOwner) {
		return Member{}, ErrRoleNotAllowed
	}

	// Slow on purpose (argon2), so it happens before the transaction and the
	// lock below.
	hash, err := HashPassword(in.Password)
	if err != nil {
		return Member{}, fmt.Errorf("hash password: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Member{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	// Lock first, count after: otherwise two requests could both see room for
	// one more person.
	if _, err := q.LockTenant(ctx, actor.TenantID); err != nil {
		return Member{}, fmt.Errorf("lock tenant: %w", err)
	}

	count, err := q.CountMembers(ctx, actor.TenantID)
	if err != nil {
		return Member{}, fmt.Errorf("count members: %w", err)
	}
	if count >= MaxMembers {
		return Member{}, ErrMemberLimit
	}

	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: in.Email, PasswordHash: hash})
	if err != nil {
		if isEmailTaken(err) {
			return Member{}, ErrEmailTaken
		}

		return Member{}, fmt.Errorf("create user: %w", err)
	}

	joinedAt, err := q.AddMembership(ctx, store.AddMembershipParams{
		UserID:   user.ID,
		TenantID: actor.TenantID,
		Role:     string(role),
	})
	if err != nil {
		return Member{}, fmt.Errorf("create membership: %w", err)
	}

	// Only ids: the audit log never holds personal data.
	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: actor.TenantID,
		UserID:   &actor.UserID,
		Action:   actionMemberAdded,
		TargetID: &user.ID,
	})
	if err != nil {
		return Member{}, fmt.Errorf("audit: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Member{}, fmt.Errorf("commit new member: %w", err)
	}

	return Member{UserID: user.ID, Email: user.Email, Role: role, JoinedAt: joinedAt}, nil
}

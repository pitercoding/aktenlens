package member_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

type page struct {
	emails []string
	next   *string
}

func getPage(t *testing.T, w world, token string, query url.Values) page {
	t.Helper()

	rec := get(w.mux, membersPath+"?"+query.Encode(), token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Members []struct {
			Email string `json:"email"`
		} `json:"members"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	out := page{next: body.NextCursor}
	for _, m := range body.Members {
		out.emails = append(out.emails, m.Email)
	}

	return out
}

// seed adds n members to tenant A, all with the same joining time when sameTime
// is true. Rows go in directly: no password hash is needed to list them.
func seed(t *testing.T, w world, tenantID uuid.UUID, n int, sameTime bool) {
	t.Helper()

	base := time.Now().Add(time.Hour).UTC()

	for i := range n {
		joined := base.Add(time.Duration(i) * time.Second)
		if sameTime {
			joined = base
		}

		_, err := w.pool.Exec(context.Background(), `
			WITH u AS (
				INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id
			)
			INSERT INTO memberships (user_id, tenant_id, role, created_at)
			SELECT id, $2, 'member', $3 FROM u`,
			fmt.Sprintf("seed%02d@example.com", i), tenantID, joined)
		if err != nil {
			t.Fatalf("seed member %d: %v", i, err)
		}
	}
}

// walk reads every page of alice's tenant and returns all e-mails in order.
func walk(t *testing.T, w world, limit string) (emails []string, sizes []int) {
	t.Helper()

	query := url.Values{}
	if limit != "" {
		query.Set("limit", limit)
	}

	for range 100 {
		p := getPage(t, w, w.alice, query)
		emails = append(emails, p.emails...)
		sizes = append(sizes, len(p.emails))

		if p.next == nil {
			return emails, sizes
		}
		query.Set("cursor", *p.next)
	}

	t.Fatal("the pages never ended")

	return nil, nil
}

func TestListMembersPages(t *testing.T) {
	// Tenant A starts with alice and carol.
	tests := []struct {
		name     string
		extra    int
		sameTime bool
		limit    string
		sizes    []int
	}{
		{"default page holds 10", 10, false, "", []int{10, 2}},
		{"exactly 10 has no next page", 8, false, "", []int{10}},
		{"a chosen limit", 3, false, "2", []int{2, 2, 1}},
		{"same joining time loses nobody", 7, true, "3", []int{3, 3, 3}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			seed(t, w, w.tenantA, tt.extra, tt.sameTime)

			emails, sizes := walk(t, w, tt.limit)

			if !slices.Equal(sizes, tt.sizes) {
				t.Fatalf("expected page sizes %v, got %v", tt.sizes, sizes)
			}
			if emails[0] != "alice@example.com" {
				t.Fatalf("expected the oldest member first, got %v", emails)
			}

			unique := slices.Clone(emails)
			slices.Sort(unique)
			if got := len(slices.Compact(unique)); got != tt.extra+2 {
				t.Fatalf("expected %d different members, got %d: %v", tt.extra+2, got, emails)
			}
		})
	}
}

// A cursor is only a position: it never widens what a tenant can see.
func TestCursorOfAnotherTenant(t *testing.T) {
	w := newWorld(t)

	first := getPage(t, w, w.alice, url.Values{"limit": {"1"}})
	if first.next == nil {
		t.Fatal("expected a next page")
	}

	stolen := getPage(t, w, w.bob, url.Values{"cursor": {*first.next}})

	for _, email := range stolen.emails {
		if email != "bob@example.com" && email != "dave@example.com" {
			t.Fatalf("tenant B saw %s", email)
		}
	}
}

func TestListMembersRejectsBadParameters(t *testing.T) {
	w := newWorld(t)

	cases := map[string]string{
		"limit=0":             "limit",
		"limit=-1":            "limit",
		"limit=101":           "limit",
		"limit=ten":           "limit",
		"cursor=not-a-cursor": "cursor",
	}

	for query, field := range cases {
		rec := get(w.mux, membersPath+"?"+query, w.alice, nil)

		var body struct {
			Errors map[string]string `json:"errors"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)

		if rec.Code != http.StatusUnprocessableEntity || body.Errors[field] == "" {
			t.Fatalf("%s: expected 422 naming %q, got %d: %s", query, field, rec.Code, rec.Body.String())
		}
	}
}

package main

import (
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/member"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// newHandler assembles the whole API: every route, wrapped in the CSRF
// protection. This is the only place that knows all the parts and connects
// them (the "composition root"). Keeping it out of main() lets a test drive
// the real, complete API with httptest.
//
// st is where uploaded files are kept. nil means "documents are disabled":
// the document routes are then not registered at all (they answer 404).
func newHandler(cfg config, pool *pgxpool.Pool, st storage.Storage, version string) (http.Handler, error) {
	protect, err := platform.CSRFProtection(cfg.TrustedOrigins...)
	if err != nil {
		return nil, err
	}

	authService := auth.NewService(pool)

	mux := http.NewServeMux()
	platform.RegisterRoutes(mux, pool, version)
	auth.NewHandler(authService, cfg.SecureCookies,
		auth.WithTrustedProxyHops(cfg.TrustedProxyHops),
	).RegisterRoutes(mux)
	member.NewHandler(authService, store.New(pool)).RegisterRoutes(mux)

	if st != nil {
		documents := document.NewService(pool, st)
		document.NewHandler(authService, documents).RegisterRoutes(mux)
	}

	// The protection wraps the whole mux, not each route: a route added later
	// cannot forget it.
	return protect(mux), nil
}

// openStorage builds the file storage chosen by the settings. It returns the
// storage (nil when documents are disabled) and a function that releases it;
// the function is always safe to call.
func openStorage(cfg config) (storage.Storage, func(), error) {
	switch cfg.StorageDriver {
	case "":
		// Return a plain nil, not a nil *Local inside the interface: that
		// would look "not nil" to the check in newHandler.
		return nil, func() {}, nil
	case "local":
		local, err := storage.NewLocal(cfg.StorageDir)
		if err != nil {
			return nil, nil, fmt.Errorf("open local storage: %w", err)
		}

		return local, func() { _ = local.Close() }, nil
	case "r2":
		r2, err := storage.NewR2(storage.R2Config{
			Endpoint:        cfg.R2Endpoint,
			Bucket:          cfg.R2Bucket,
			AccessKeyID:     cfg.R2AccessKeyID,
			SecretAccessKey: cfg.R2SecretAccessKey,
		})
		if err != nil {
			// NewR2 never puts the keys in its errors.
			return nil, nil, fmt.Errorf("open R2 storage: %w", err)
		}

		// Nothing to release: the client holds no open files.
		return r2, func() {}, nil
	default:
		// loadConfig already rejects other drivers; this guards a future driver
		// added there but forgotten here.
		return nil, nil, fmt.Errorf("unsupported storage driver %q", cfg.StorageDriver)
	}
}

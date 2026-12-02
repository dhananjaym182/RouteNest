package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"routenest/internal/accounts"
	"routenest/internal/adminauth"
	"routenest/internal/platform"
	accountstore "routenest/internal/store/accounts"
	storeadminauth "routenest/internal/store/adminauth"
)

// SetupFreshHeadless prepares a confirmed-fresh local data directory for a
// headless deployment. It creates the empty client-key store, generates one
// installation-specific administrator bootstrap secret, and writes only its
// verifier. The secret is delivered once to the controlling terminal; no
// password or recovery code is stored in plaintext by this command.
func SetupFreshHeadless(ctx context.Context) (err error) {
	tty, err := openControllingTerminal()
	if err != nil {
		return fmt.Errorf("headless setup requires a local controlling terminal: %w", err)
	}
	defer func() { err = errors.Join(err, tty.Close()) }()

	dataDir, err := SecurityDataDir()
	if err != nil {
		return err
	}
	if err := platform.EnsurePrivateDir(dataDir); err != nil {
		return err
	}
	if err := verifySetupOwner(dataDir); err != nil {
		return err
	}

	authDir := filepath.Join(dataDir, "admin-auth")
	state, inspectErr := storeadminauth.Inspect(ctx, dataDir)
	if inspectErr == nil {
		if state.Initialized {
			return fmt.Errorf("administrator is already configured; setup only applies to a fresh installation")
		}
		if state.BootstrapPHC != "" {
			return fmt.Errorf("administrator bootstrap is already prepared; start RouteNest and use the previously printed one-time secret")
		}
	} else if errors.Is(inspectErr, storeadminauth.ErrMissing) {
		if _, statErr := os.Lstat(authDir); statErr == nil {
			return fmt.Errorf("administrator authority is incomplete; refusing to reinitialize an uncertain data directory")
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("inspect administrator authority: %w", statErr)
		}
	} else {
		return fmt.Errorf("verify fresh administrator authority: %w", inspectErr)
	}

	poolPath := platform.ResolveDataPath(accountstore.FileName, nil)
	fresh, err := accounts.FreshPoolInitializationAllowed(poolPath)
	if err != nil {
		return err
	}
	if !fresh {
		return fmt.Errorf("client authentication storage is not a confirmed fresh installation; restore it instead of reinitializing")
	}
	previous, existed := os.LookupEnv(accounts.InitializeEmptyAccountStoreEnv)
	if err := os.Setenv(accounts.InitializeEmptyAccountStoreEnv, "true"); err != nil {
		return err
	}
	defer func() {
		if existed {
			_ = os.Setenv(accounts.InitializeEmptyAccountStoreEnv, previous)
		} else {
			_ = os.Unsetenv(accounts.InitializeEmptyAccountStoreEnv)
		}
	}()
	if err := accounts.PoolStorageError(); err != nil {
		return fmt.Errorf("initialize client authentication storage: %w", err)
	}

	deliver := func(secret string) error {
		_, writeErr := fmt.Fprintf(tty, "\nRouteNest one-time administrator bootstrap secret:\n\n  %s\n\nStart RouteNest, open the local admin console over an SSH tunnel, and replace this secret with a permanent password. The setup also issues a recovery code that is shown once.\n\n", secret)
		return writeErr
	}
	if err := platform.EnsurePrivateDir(authDir); err != nil {
		return err
	}
	repo, err := storeadminauth.Open(authDir)
	if err != nil {
		return fmt.Errorf("open administrator authority: %w", err)
	}
	defer func() { err = errors.Join(err, repo.Close()) }()
	if _, err := adminauth.NewService(repo, adminauth.Options{DeliverBootstrap: deliver}); err != nil {
		return fmt.Errorf("prepare administrator bootstrap: %w", err)
	}
	_, err = fmt.Fprintf(tty, "Headless setup prepared in %s. Start the service, then open http://127.0.0.1:3457/admin/ through a local SSH tunnel.\n", dataDir)
	return err
}

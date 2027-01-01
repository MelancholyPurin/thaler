package core

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/melancholypurin/thaler/internal/coded"
)

// The lock file beside the database (thaler.db.lock) says that a Thaler is using it.
// Every Thaler that opens the database holds a shared lock on it for as long as it is
// open; a restore needs it alone. Without it, a restore run while the interface is open
// in another terminal would move the database aside under it, and everything typed
// there afterwards would go into the file that was set aside, not the one in place.
//
// The lock is the system's (flock), not the file: it ends with the process, so a
// Thaler that crashed leaves the file behind but never the lock, and the file is never
// removed (removing it would let two Thalers lock two different files). It is a file of
// its own because SQLite keeps its own locks on the database file.

// lockPath is the lock file of the database at dbPath.
func lockPath(dbPath string) string { return dbPath + ".lock" }

// lockShared marks the database at dbPath as in use. It is refused while a restore
// holds the lock. Closing the file it returns lets go.
func lockShared(dbPath string) (*os.File, error) {
	return takeLock(dbPath, syscall.LOCK_SH, coded.New("database_being_restored", map[string]any{"Path": dbPath}))
}

// lockAlone takes the database at dbPath for a restore. It is refused while any other
// Thaler has it open, in this process or another. Closing the file it returns lets go.
func lockAlone(dbPath string) (*os.File, error) {
	return takeLock(dbPath, syscall.LOCK_EX, coded.New("database_in_use", map[string]any{"Path": dbPath}))
}

// takeLock locks the lock file of dbPath, creating it, without waiting: held is the
// error when someone else holds a lock that this one cannot share.
func takeLock(dbPath string, how int, held error) (*os.File, error) {
	path := lockPath(dbPath)
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", coded.New("database_lock", map[string]any{"Path": path}), err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err == nil {
		return f, nil
	}
	f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, held
	}
	return nil, fmt.Errorf("%w: %w", coded.New("database_lock", map[string]any{"Path": path}), err)
}

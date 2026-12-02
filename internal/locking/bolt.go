package locking

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.etcd.io/bbolt"
)

var (
	ErrLockedByOther = errors.New("resource is locked by another process")
	locksBucket      = []byte("locks")
)

// BoltLockManager provides thread-safe locking backed by BoltDB.
type BoltLockManager struct {
	db   *bbolt.DB
	lock sync.Mutex
}

func NewBoltLockManager(dbPath string) (*BoltLockManager, error) {
	db, err := bbolt.Open(dbPath, 0o600, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to open bbolt database: %w", err)
	}
	return &BoltLockManager{db: db}, nil
}

// Lock acquires a lock on resource for owner. Returns an error wrapping ErrLockedByOther if held by another owner.
func (blm *BoltLockManager) Lock(resource, owner string) error {
	blm.lock.Lock()
	defer blm.lock.Unlock()

	err := blm.db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(locksBucket)
		if err != nil {
			return fmt.Errorf("failed to create or retrieve locks bucket: %w", err)
		}
		if existingOwner := b.Get([]byte(resource)); existingOwner != nil {
			if string(existingOwner) == owner {
				return nil
			}
			return fmt.Errorf("%w: resource '%s' is locked by PR #%s", ErrLockedByOther, resource, string(existingOwner))
		}
		if err := b.Put([]byte(resource), []byte(owner)); err != nil {
			return fmt.Errorf("failed to put lock: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to update database in Lock: %w", err)
	}
	return nil
}

// Unlock releases the lock on the specified resource.
func (blm *BoltLockManager) Unlock(resource string) error {
	blm.lock.Lock()
	defer blm.lock.Unlock()

	err := blm.db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(locksBucket)
		if err != nil {
			return fmt.Errorf("failed to create or retrieve locks bucket: %w", err)
		}
		if err := b.Delete([]byte(resource)); err != nil {
			return fmt.Errorf("failed to delete lock: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to update database in Unlock: %w", err)
	}
	return nil
}

// UnlockByOwner releases all locks matching the resource key prefix held by owner,
// returning the unlocked resource suffixes (e.g. project names when prefix is "owner/repo/").
func (blm *BoltLockManager) UnlockByOwner(prefix, owner string) ([]string, error) {
	blm.lock.Lock()
	defer blm.lock.Unlock()

	var unlocked []string
	err := blm.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket(locksBucket)
		if b == nil {
			return nil
		}
		var keysToDelete [][]byte
		err := b.ForEach(func(k, v []byte) error {
			if string(v) != owner {
				return nil
			}
			if name, ok := strings.CutPrefix(string(k), prefix); ok {
				keysToDelete = append(keysToDelete, append([]byte(nil), k...))
				unlocked = append(unlocked, name)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("failed to iterate locks bucket: %w", err)
		}
		for _, k := range keysToDelete {
			if err := b.Delete(k); err != nil {
				return fmt.Errorf("failed to delete lock %q: %w", string(k), err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to unlock by owner: %w", err)
	}
	return unlocked, nil
}

// GetLockOwner returns the current owner of the lock for the specified resource.
func (blm *BoltLockManager) GetLockOwner(resource string) (string, error) {
	blm.lock.Lock()
	defer blm.lock.Unlock()

	var owner string
	err := blm.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket(locksBucket)
		if b == nil {
			return nil
		}
		if ownerBytes := b.Get([]byte(resource)); ownerBytes != nil {
			owner = string(ownerBytes)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("failed to read database in GetLockOwner: %w", err)
	}
	return owner, nil
}

// Close closes the BoltDB database connection.
func (blm *BoltLockManager) Close() error {
	if err := blm.db.Close(); err != nil {
		return fmt.Errorf("failed to close database: %w", err)
	}
	return nil
}

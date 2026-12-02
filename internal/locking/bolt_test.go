package locking

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoltLockManager(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	mgr, err := NewBoltLockManager(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, mgr.Close())
	})

	owner, err := mgr.GetLockOwner("org/repo/app1")
	require.NoError(t, err)
	assert.Empty(t, owner)

	require.NoError(t, mgr.Lock("org/repo/app1", "10"))
	require.NoError(t, mgr.Lock("org/repo/app1", "10")) // idempotent for same owner

	owner, err = mgr.GetLockOwner("org/repo/app1")
	require.NoError(t, err)
	assert.Equal(t, "10", owner)

	err = mgr.Lock("org/repo/app1", "11")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockedByOther))

	require.NoError(t, mgr.Lock("org/repo/app2", "10"))
	require.NoError(t, mgr.Lock("org/repo/app3", "11"))
	require.NoError(t, mgr.Lock("other/repo/app1", "10"))

	unlocked, err := mgr.UnlockByOwner("org/repo/", "10")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"app1", "app2"}, unlocked)

	owner, err = mgr.GetLockOwner("org/repo/app1")
	require.NoError(t, err)
	assert.Empty(t, owner)

	owner, err = mgr.GetLockOwner("org/repo/app3")
	require.NoError(t, err)
	assert.Equal(t, "11", owner)

	owner, err = mgr.GetLockOwner("other/repo/app1")
	require.NoError(t, err)
	assert.Equal(t, "10", owner)

	require.NoError(t, mgr.Unlock("org/repo/app3"))
	owner, err = mgr.GetLockOwner("org/repo/app3")
	require.NoError(t, err)
	assert.Empty(t, owner)
}

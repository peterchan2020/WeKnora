package service

// The lease a turn holds on its mastery path: one turn at a time, given up
// when the turn ends however it ended, and held by nobody for good.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestMasteryPathLeaseHoldsAPathForOneTurn(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	leases := newMasteryPathLeases(func() time.Time { return now })

	releaseFirst, _, busy := leases.acquire("path-1", "session-a", "turn-1")
	require.False(t, busy)

	// Another conversation's turn on the same path is refused, and is told
	// whose the path is.
	_, holder, busy := leases.acquire("path-1", "session-b", "turn-2")
	require.True(t, busy)
	require.Equal(t, masteryPathLease{sessionID: "session-a", turnID: "turn-1", acquiredAt: now}, holder)

	// Another path is another lease.
	releaseOther, _, busy := leases.acquire("path-2", "session-b", "turn-2")
	require.False(t, busy)

	// The turn that holds it takes it again, as a turn resumed does: the
	// path is still that turn's, and no other is let in.
	again, _, busy := leases.acquire("path-1", "session-a", "turn-1")
	require.False(t, busy)
	_, _, busy = leases.acquire("path-1", "session-b", "turn-2")
	require.True(t, busy)

	// A turn is one holder, however many times it asked: either of its
	// releases gives the path up when the turn ends, and a release that comes
	// twice is harmless.
	again()
	releaseFirst()
	releaseFirst()
	_, _, busy = leases.acquire("path-1", "session-b", "turn-2")
	require.False(t, busy)
	_, _, busy = leases.acquire("path-2", "session-c", "turn-3")
	require.True(t, busy, "the other path is still held by its own turn")
	releaseOther()
	_, _, busy = leases.acquire("path-2", "session-c", "turn-3")
	require.False(t, busy)
}

func TestMasteryPathLeaseDoesNotHoldAPathForGood(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	leases := newMasteryPathLeases(func() time.Time { return now })
	lost, _, _ := leases.acquire("path-1", "session-a", "turn-1")

	now = now.Add(masteryLeaseMaxAge - time.Second)
	_, _, busy := leases.acquire("path-1", "session-b", "turn-2")
	require.True(t, busy, "a lease younger than any turn still holds the path")

	// No turn runs as long as the lease may live: past that age it is
	// nobody's, the turn that took it being long gone.
	now = now.Add(2 * time.Second)
	taken, _, busy := leases.acquire("path-1", "session-b", "turn-2")
	require.False(t, busy)

	// A release arriving late from the turn that lost the path leaves the
	// new holder's lease alone.
	lost()
	_, _, busy = leases.acquire("path-1", "session-c", "turn-3")
	require.True(t, busy)
	taken()
	_, _, busy = leases.acquire("path-1", "session-c", "turn-3")
	require.False(t, busy)
}

// A turn holds the path its session is bound to, from before anything of the
// turn touches it until the turn ends; a second conversation on the same path
// is refused while the first is working on it, and takes it once it has.
func TestHoldTurnPathLeasesTheBoundPath(t *testing.T) {
	fixture := newMasteryServiceFixture(t)
	service := fixture.service.(*masteryService)
	service.leases = newMasteryPathLeases(time.Now)
	path := fixture.create(context.Background(), "learner", "", "Diagonalise a matrix")
	bind := func(sessionID string) {
		require.NoError(t, service.paths.BindSession(context.Background(), &types.MasteryPathSession{
			SessionID: sessionID, TenantID: 7, UserID: "learner", PathID: path.ID,
		}))
	}
	bind("session-a")
	bind("session-b")
	ctx := context.Background()

	// A session on no path holds nothing, and asks for nothing.
	release, err := service.HoldTurnPath(ctx, 7, "session-none", "turn-1")
	require.NoError(t, err)
	require.Nil(t, release)

	release, err = service.HoldTurnPath(ctx, 7, "session-a", "turn-1")
	require.NoError(t, err)
	require.NotNil(t, release)

	_, err = service.HoldTurnPath(ctx, 7, "session-b", "turn-2")
	require.ErrorIs(t, err, ErrMasteryPathBusy)
	var busy *MasteryPathBusyError
	require.ErrorAs(t, err, &busy)
	require.Equal(t, path.ID, busy.PathID)
	require.Equal(t, "session-a", busy.Holder)
	require.Contains(t, err.Error(), "Wait for that turn to finish, then send the message again")

	// The turn that holds the path asks again without complaint.
	again, err := service.HoldTurnPath(ctx, 7, "session-a", "turn-1")
	require.NoError(t, err)
	require.NotNil(t, again)

	release()
	again()
	release, err = service.HoldTurnPath(ctx, 7, "session-b", "turn-2")
	require.NoError(t, err, "the path is free once the turn on it has ended")
	require.NotNil(t, release)
	release()
}

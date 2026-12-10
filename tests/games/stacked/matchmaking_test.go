package stacked_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
)

func room() []bitbuf.Field {
	f := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 33)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16))}
	for range 4 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	f[3].Int, f[5].Int = 7, 8
	for range 25 {
		f = append(f, bitbuf.Int(bitbuf.U32, 0))
	}
	for range 3 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	return append(f, bitbuf.Bytes(bitbuf.String, []byte("table")))
}

func TestBrowseVisibilityAndUnknownFilters(t *testing.T) {
	full, private, malformed := room(), room(), room()
	full[3].Int = 0
	private[3].Int, private[4].Int, private[5].Int = 0, 0, 8
	malformed[0].Bytes = make([]byte, 25)
	q := []bitbuf.Field{bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0)}
	rooms := []matchmaking.Candidate{{Info: room(), Order: 2}, {Info: full}, {Info: private}, {Info: malformed}, {Info: room(), Order: 1}}
	got := stacked.Search(q, rooms)
	require.Len(t, got, 1, "visibility/order/limit incorrect")
	require.EqualValues(t, 1, got[0].Order, "visibility/order/limit incorrect")
	q[0].Int = 99
	require.Empty(t, stacked.Search(q, rooms), "unknown filter was silently broadened")
}

func TestRetailQuickGameQuery(t *testing.T) {
	// Captured after signup: service 5 task 5, context zero,
	// I32 kind 7, I32 limit 35, U32 flag 0, U32 zero.
	q := []bitbuf.Field{bitbuf.Int(bitbuf.I32, 7), bitbuf.Int(bitbuf.I32, 35), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 0)}
	open, other, full := room(), room(), room()
	other[10].Int = 1
	full[3].Int = 0
	rooms := []matchmaking.Candidate{{Info: other, Order: 1}, {Info: full, Order: 2}, {Info: open, Order: 3}}
	got := stacked.Search(q, rooms)
	require.Len(t, got, 1, "Quick Game flag or available-seat filtering failed")
	require.EqualValues(t, 3, got[0].Order, "Quick Game flag or available-seat filtering failed")
	q[2].Int = 1
	got = stacked.Search(q, rooms)
	require.Len(t, got, 1, "Quick Game ignored the requested flag")
	require.EqualValues(t, 1, got[0].Order, "Quick Game ignored the requested flag")
	q[3].Int = 1
	require.Empty(t, stacked.Search(q, rooms), "unmapped query suffix was ignored")
	bad := room()
	bad[3].Int = 9
	require.Error(t, stacked.ValidateSession(bad), "accepted more free seats than capacity")
}

func TestDetailedSearchAppliesEveryCriterion(t *testing.T) {
	// Independent table from the builder/serializer offsets, including the
	// distinct stake fields used by the flag-zero and flag-one menu branches.
	for _, tc := range []struct {
		kind uint64
		cols []int
	}{
		{2, []int{10, 31}},
		{3, []int{10, 12}},
		{4, []int{10, 7}},
		{5, []int{10, 7, 31}},
		{6, []int{10, 12, 31}},
	} {
		f := room()
		f[10].Int, f[7].Int, f[12].Int, f[31].Int = 1, 4, 2000, 2
		q := []bitbuf.Field{bitbuf.Int(bitbuf.I32, tc.kind), bitbuf.Int(bitbuf.I32, 35)}
		for _, col := range tc.cols {
			q = append(q, bitbuf.Int(bitbuf.U32, f[col].Int))
		}
		q = append(q, bitbuf.Int(bitbuf.U32, 0))
		rooms := []matchmaking.Candidate{{Info: f, Order: 1}}
		require.Len(t, stacked.Search(q, rooms), 1, "kind %d did not match its selected criteria", tc.kind)
		for i := range tc.cols {
			old := q[i+2].Int
			q[i+2].Int = old ^ 1
			require.Empty(t, stacked.Search(q, rooms), "kind %d ignored criterion %d", tc.kind, i)
			q[i+2].Int = old
		}
		q[2].Type = bitbuf.I32
		require.Empty(t, stacked.Search(q, rooms), "kind %d accepted the wrong scalar type", tc.kind)
	}
}

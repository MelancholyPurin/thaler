package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// A restore is refused while another Thaler has the database open: that one would go
// on writing to the database that was set aside. One that has been closed, or that has
// another database open, does not stand in the way.
func Test_RestoreBackup_inUse(t *testing.T) {
	type observed struct {
		Err      string
		Accounts []string // in the database afterwards
		Replaced bool     // the old database was set aside
	}
	const inUse = "the database {db} is open in another Thaler: close it there first; nothing was changed"
	tcs := []struct {
		name   string
		open   []string // the databases of the folder that other Thalers have open
		closed []string // those opened and closed again before
		want   observed
	}{
		{
			name: "another Thaler has the database open",
			open: []string{"thaler.db"},
			want: observed{Err: inUse, Accounts: []string{"Assets:Live"}},
		},
		{
			name: "two have it open",
			open: []string{"thaler.db", "thaler.db"},
			want: observed{Err: inUse, Accounts: []string{"Assets:Live"}},
		},
		{
			name:   "it was open, and has been closed",
			closed: []string{"thaler.db"},
			want:   observed{Accounts: []string{"Assets:Old"}, Replaced: true},
		},
		{
			name: "another database in the same folder is open",
			open: []string{"other.db"},
			want: observed{Accounts: []string{"Assets:Old"}, Replaced: true},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// given
			dir := dbDir(t)
			dbPath := filepath.Join(dir, "thaler.db")
			ledgerWith(t, dbPath, "Assets:Live")
			backup := filepath.Join(dbDir(t), "backup.db")
			ledgerWith(t, backup, "Assets:Old")
			for _, name := range tc.open {
				st, err := Open(t.Context(), filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { st.Close() })
			}
			for _, name := range tc.closed {
				st, err := Open(t.Context(), filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
			}

			// when
			res, err := RestoreBackup(t.Context(), backup, dbPath, "")

			// then
			got := observed{
				Err:      strings.ReplaceAll(errText(err), dbPath, "{db}"),
				Accounts: accountNames(t, dbPath),
				Replaced: res.Replaced != "",
			}
			if diff := cmp.Diff(tc.want, got, equalEmpty); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// While a restore holds the database, a Thaler that starts is refused instead of
// opening a file that is about to be swapped.
func Test_Open_whileRestoring(t *testing.T) {
	tcs := []struct {
		name    string
		wantErr string
	}{
		{name: "during a restore", wantErr: "a backup is being restored into {db}: try again when that has finished"},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// given
			dbPath := filepath.Join(dbDir(t), "thaler.db")
			ledgerWith(t, dbPath, "Assets:Live")
			restoring, err := lockAlone(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { restoring.Close() })

			// when
			_, err = Open(t.Context(), dbPath)

			// then
			checkErr(t, err, strings.ReplaceAll(tc.wantErr, "{db}", dbPath), nil)
		})
	}
}

// A Thaler lets go of the database when it closes it, and when opening it fails after
// the lock was taken, so that neither stands in the way of a restore.
func Test_Open_releasesLock(t *testing.T) {
	tcs := []struct {
		name    string
		db      func(t *testing.T) string // makes the database, and returns its path
		wantErr string                    // of opening it; {db} is the path
	}{
		{
			name: "opened and closed",
			db: func(t *testing.T) string {
				p := filepath.Join(dbDir(t), "thaler.db")
				ledgerWith(t, p, "Assets:Live")
				return p
			},
		},
		{
			name:    "a database of a newer version, refused",
			db:      func(t *testing.T) string { return oldDatabase(t, atVersion(29991231235959, false)...) },
			wantErr: "database has migration 29991231235959 that this build does not know; update thaler",
		},
		{
			name: "a file that is not a database",
			db: func(t *testing.T) string {
				p := filepath.Join(dbDir(t), "thaler.db")
				if err := os.WriteFile(p, []byte("this is not a database, it is long enough to be read as one"), 0o600); err != nil {
					t.Fatal(err)
				}
				return p
			},
			wantErr: "opening {db}: file is not a database (26)",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// given
			dbPath := tc.db(t)
			st, openErr := Open(t.Context(), dbPath)
			closeAll(t, st)

			// when
			lock, err := lockAlone(dbPath)

			// then
			checkErr(t, openErr, strings.ReplaceAll(tc.wantErr, "{db}", dbPath), nil)
			if err != nil {
				t.Fatalf("the database is still held: %v", err)
			}
			lock.Close()
		})
	}
}

// closeAll closes st if opening it worked.
func closeAll(t *testing.T, st *Local) {
	t.Helper()
	if st == nil {
		return
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

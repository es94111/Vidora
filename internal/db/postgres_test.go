package db

import "testing"

func TestPostgresBinds(t *testing.T) {
	query := `SELECT ?, '?''?', "?" /* ? */, $fn$?$fn$, ? -- ?` + "\nWHERE key = ?"
	want := `SELECT $1, '?''?', "?" /* ? */, $fn$?$fn$, $2 -- ?` + "\nWHERE key = $3"
	if got := postgresBinds(query); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

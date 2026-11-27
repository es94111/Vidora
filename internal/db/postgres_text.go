package db

import "strings"

// PostgreSQL text cannot store NUL. Encode NUL and the escape byte as
// distinct, prefix-free sequences that preserve byte order under COLLATE C.
var postgresTextEncoder = strings.NewReplacer("\x00", "\x01\x01", "\x01", "\x01\x02")
var postgresTextDecoder = strings.NewReplacer("\x01\x01", "\x00", "\x01\x02", "\x01")

// EncodePostgresText preserves SQLCipher text when writing through native pgx.
// The database/sql adapter applies this automatically to bound values.
func EncodePostgresText(text string) string {
	return postgresTextEncoder.Replace(text)
}

// DecodePostgresText undoes EncodePostgresText for reads made via native pgx.
func DecodePostgresText(text string) string {
	return postgresTextDecoder.Replace(text)
}

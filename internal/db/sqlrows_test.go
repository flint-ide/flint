package db

import "testing"

func TestRefuseLoneTransaction(t *testing.T) {
	for sql, refused := range map[string]bool{
		"BEGIN":                              true,
		"begin transaction ;":                true,
		"-- start\nSTART TRANSACTION":        true,
		"SAVEPOINT s":                        true,
		"BEGIN; UPDATE t SET a = 1; COMMIT;": false,
		"START REPLICA":                      false,
		"COMMIT":                             false,
		"SELECT 'BEGIN'":                     false,
	} {
		if err := refuseLoneTransaction(sql); (err != nil) != refused {
			t.Errorf("refuseLoneTransaction(%q) = %v, want refused %v", sql, err, refused)
		}
	}
}

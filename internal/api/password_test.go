package api

import "testing"

func TestPassword(t *testing.T) {
	a, err := hashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := hashPassword("correct horse")
	if a == b {
		t.Error("same password gave the same hash: salt is missing")
	}
	if !checkPassword(a, "correct horse") {
		t.Error("right password rejected")
	}
	if checkPassword(a, "wrong horse") || checkPassword("garbage", "x") {
		t.Error("wrong password accepted")
	}
}

package main

import (
	"reflect"
	"testing"
)

func TestFlagsFirstMovesRoleBeforeThePositionalName(t *testing.T) {
	got := flagsFirst([]string{"phone", "--role", "owner"})
	want := []string{"--role", "owner", "phone"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flagsFirst = %v, want %v", got, want)
	}
}

func TestFlagsFirstKeepsTheDocumentedOrder(t *testing.T) {
	args := []string{"--role", "owner", "phone"}
	if got := flagsFirst(args); !reflect.DeepEqual(got, args) {
		t.Fatalf("flagsFirst = %v, want %v", got, args)
	}
}

func TestFlagsFirstDoesNotSwallowTheNameForBooleanFlags(t *testing.T) {
	got := flagsFirst([]string{"phone", "-h"})
	want := []string{"-h", "phone"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flagsFirst = %v, want %v", got, want)
	}
}

func TestFlagsFirstAcceptsTheEqualsForm(t *testing.T) {
	got := flagsFirst([]string{"phone", "--role=owner"})
	want := []string{"--role=owner", "phone"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flagsFirst = %v, want %v", got, want)
	}
}

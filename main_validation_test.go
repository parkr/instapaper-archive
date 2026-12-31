package main

import (
	"strings"
	"testing"
)

func TestValidateClientConfig(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		email        string
		password     string
		wantErr      string
	}{
		{
			name:         "valid config",
			clientID:     "id",
			clientSecret: "secret",
			email:        "user@example.com",
			password:     "pw",
		},
		{
			name:         "missing client ID",
			clientSecret: "secret",
			email:        "user@example.com",
			password:     "pw",
			wantErr:      "INSTAPAPER_CLIENT_ID",
		},
		{
			name:         "whitespace client ID",
			clientID:     "  \t\n ",
			clientSecret: "secret",
			email:        "user@example.com",
			password:     "pw",
			wantErr:      "INSTAPAPER_CLIENT_ID",
		},
		{
			name:     "missing client secret",
			clientID: "id",
			email:    "user@example.com",
			password: "pw",
			wantErr:  "INSTAPAPER_CLIENT_SECRET",
		},
		{
			name:         "whitespace client secret",
			clientID:     "id",
			clientSecret: "   ",
			email:        "user@example.com",
			password:     "pw",
			wantErr:      "INSTAPAPER_CLIENT_SECRET",
		},
		{
			name:         "missing email",
			clientID:     "id",
			clientSecret: "secret",
			password:     "pw",
			wantErr:      "-email",
		},
		{
			name:         "whitespace email",
			clientID:     "id",
			clientSecret: "secret",
			email:        "\t ",
			password:     "pw",
			wantErr:      "-email",
		},
		{
			name:         "missing password",
			clientID:     "id",
			clientSecret: "secret",
			email:        "user@example.com",
			wantErr:      "password",
		},
		{
			name:         "whitespace password",
			clientID:     "id",
			clientSecret: "secret",
			email:        "user@example.com",
			password:     " \n ",
			wantErr:      "password",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateClientConfig(tc.clientID, tc.clientSecret, tc.email, tc.password)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidateAuthEnvAndEmail(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		email        string
		wantErr      string
	}{
		{
			name:         "valid values",
			clientID:     "id",
			clientSecret: "secret",
			email:        "user@example.com",
		},
		{
			name:         "missing client ID",
			clientSecret: "secret",
			email:        "user@example.com",
			wantErr:      "INSTAPAPER_CLIENT_ID",
		},
		{
			name:     "missing client secret",
			clientID: "id",
			email:    "user@example.com",
			wantErr:  "INSTAPAPER_CLIENT_SECRET",
		},
		{
			name:         "missing email",
			clientID:     "id",
			clientSecret: "secret",
			wantErr:      "-email",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAuthEnvAndEmail(tc.clientID, tc.clientSecret, tc.email)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestNewInstapaperClientValidatesConfigBeforeAuth(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		email        string
		password     string
		wantErr      string
	}{
		{
			name:         "empty client ID",
			clientID:     "",
			clientSecret: "secret",
			email:        "user@example.com",
			password:     "pw",
			wantErr:      "INSTAPAPER_CLIENT_ID",
		},
		{
			name:         "empty client secret",
			clientID:     "id",
			clientSecret: "",
			email:        "user@example.com",
			password:     "pw",
			wantErr:      "INSTAPAPER_CLIENT_SECRET",
		},
		{
			name:         "empty email",
			clientID:     "id",
			clientSecret: "secret",
			email:        "",
			password:     "pw",
			wantErr:      "-email",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INSTAPAPER_CLIENT_ID", tc.clientID)
			t.Setenv("INSTAPAPER_CLIENT_SECRET", tc.clientSecret)

			client, err := newInstapaperClient(tc.email, tc.password)
			if client != nil {
				t.Fatalf("expected nil client, got: %+v", client)
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

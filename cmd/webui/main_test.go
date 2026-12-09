/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCAClient_FP11_F_02 trusts the CA of a PEM file, e.g. of a self-hosted Gitea.
func TestCAClient_FP11_F_02(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.crt")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caFile, block, 0o600); err != nil {
		t.Fatal(err)
	}

	client, err := caClient(caFile, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(srv.URL) //nolint:noctx // a test request
	if err != nil {
		t.Fatalf("the client does not trust the CA: %v", err)
	}
	_ = resp.Body.Close()

	plain := &http.Client{Timeout: 5 * time.Second}
	if resp, err := plain.Get(srv.URL); err == nil { //nolint:noctx // a test request
		_ = resp.Body.Close()
		t.Fatal("a client without the CA must not trust the test server")
	}

	empty := filepath.Join(dir, "empty.crt")
	if err := os.WriteFile(empty, []byte("no certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := caClient(empty, time.Second); err == nil {
		t.Error("a file without a certificate must be refused")
	}
	if _, err := caClient(filepath.Join(dir, "missing.crt"), time.Second); err == nil {
		t.Error("a missing file must be refused")
	}
}

package main

import "net/http"

// version is set at build time: go build -ldflags "-X main.version=v1.2.3"
// (the release workflow and the Dockerfile pass it).
var version = "dev"

func (s *server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

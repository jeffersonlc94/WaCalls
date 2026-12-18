package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
)

// refreshWAVersion asks web.whatsapp.com for the current WhatsApp Web version and
// makes whatsmeow announce it. Without this, a whatsmeow build older than a few
// months is refused with "Client outdated (405)" and QR pairing never shows a code.
func refreshWAVersion(ctx context.Context, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	v, err := whatsmeow.GetLatestVersion(ctx, &http.Client{Timeout: 15 * time.Second})
	if err != nil || v == nil {
		log.Warn("could not fetch the current WhatsApp Web version; using the built-in one", "err", err, "builtin", store.GetWAVersion().String())
		return
	}
	store.SetWAVersion(*v)
	log.Info("WhatsApp Web version", "version", v.String())
}

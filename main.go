package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"transparent-device-manager/internal/app"
	"transparent-device-manager/internal/store"
)

func main() {
	addr := env("PORT", "8080")
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		log.Fatal("DATABASE_URL is required (Render PostgreSQL Internal Database URL)")
	}
	adminPassword := os.Getenv("ADMIN_PASSWORD")
	if len(adminPassword) < 12 {
		log.Fatal("ADMIN_PASSWORD must be at least 12 characters")
	}
	cookieSecure := strings.EqualFold(env("COOKIE_SECURE", "true"), "true")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	db, err := store.Open(ctx, dsn)
	if err != nil {
		log.Fatalf("database connection/migration failed: %v", err)
	}
	defer db.Close()

	if err := db.EnsureAdmin(ctx, adminPassword); err != nil {
		log.Fatalf("admin initialization failed: %v", err)
	}

	server := app.New(db, cookieSecure)
	mux := http.NewServeMux()
	server.RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":" + addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("transparent device manager listening on :%s", addr)
	log.Fatal(httpServer.ListenAndServe())
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self' wss:; img-src 'self' data:; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

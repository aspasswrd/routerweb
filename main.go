package main

import (
	"context"
	"database/sql"
	"html/template"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type Device struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	Mode string `json:"mode"`
}

var modes = map[string]string{
	"direct":    "Напрямую",
	"selective": "Выборочно",
	"foreign":   "Всё кроме РФ",
	"force":     "Всё через VPN",
}

func main() {
	address := os.Getenv("LISTEN_ADDR")
	if address == "" {
		address = ":8080"
	}
	var store deviceStore
	var db *sql.DB
	if os.Getenv("DATABASE_URL") != "" || os.Getenv("PGHOST") != "" {
		var err error
		db, err = sql.Open("pgx", os.Getenv("DATABASE_URL"))
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err = db.ExecContext(ctx, `
            CREATE TABLE IF NOT EXISTS devices (
                id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
                name text NOT NULL,
                mac text NOT NULL UNIQUE,
                mode text NOT NULL
            )
        `)
		cancel()
		if err != nil {
			log.Fatalf("could not initialize PostgreSQL: %v", err)
		}
		store = &postgresStore{db: db}
	} else {
		var err error
		store, err = openJSONStore()
		if err != nil {
			log.Fatal(err)
		}
	}

	page := template.Must(template.ParseFiles("static/index.html"))
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if db != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := db.PingContext(ctx); err != nil {
				http.Error(w, "PostgreSQL unavailable", http.StatusServiceUnavailable)
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		devices, err := store.list(r.Context())
		if err != nil {
			log.Print(err)
			http.Error(w, "Не удалось загрузить устройства", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(w, struct {
			Devices []Device
			Modes   map[string]string
		}{devices, modes}); err != nil {
			log.Print(err)
		}
	})
	mux.HandleFunc("POST /devices", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Некорректная форма", http.StatusBadRequest)
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		mac, err := net.ParseMAC(r.FormValue("mac"))
		mode := r.FormValue("mode")
		if err != nil || len(mac) != 6 || name == "" || len([]rune(name)) > 40 || modes[mode] == "" {
			http.Error(w, "Проверьте имя, MAC-адрес и режим", http.StatusBadRequest)
			return
		}
		if err := store.save(r.Context(), Device{Name: name, MAC: mac.String(), Mode: mode}); err != nil {
			log.Print(err)
			http.Error(w, "Не удалось сохранить устройство", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("routerweb listening on %s", address)
	log.Fatal(server.ListenAndServe())
}

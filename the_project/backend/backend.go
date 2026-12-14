package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	_ "github.com/lib/pq" // To register the driver.
	"github.com/nats-io/nats.go"
)

var (
	Db *sql.DB
	Nc *nats.Conn
)

// LogEntry defines the structure of your JSON log output.
type LogEntry struct {
	Time     string              `json:"time"`
	Method   string              `json:"method"`
	Path     string              `json:"path"`
	Query    map[string][]string `json:"query_params,omitempty"`
	Body     any                 `json:"body,omitempty"`
	Duration string              `json:"duration"`
}

func SimpleLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// 1. Capture GET / Query parameters
		queryParams := r.URL.Query()

		// 2. Safely capture the request body without consuming it permanently
		var bodyData any
		if r.Body != nil {
			bodyBytes, err := io.ReadAll(r.Body)
			if err == nil && len(bodyBytes) > 0 {
				// IMPORTANT: Restore the body so downstream handlers can still read it
				r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

				// Try to parse the body as JSON if applicable, otherwise keep as a string
				var jsonMap map[string]any
				if json.Unmarshal(bodyBytes, &jsonMap) == nil {
					bodyData = jsonMap
				} else {
					bodyData = string(bodyBytes)
				}
			}
		}

		// Serve the next handler
		next.ServeHTTP(w, r)

		// 3. Construct the log entry
		entry := LogEntry{
			Time:     start.Format(time.RFC3339),
			Method:   r.Method,
			Path:     r.URL.Path,
			Query:    queryParams,
			Body:     bodyData,
			Duration: time.Since(start).String(),
		}

		// 4. Marshal and output as a JSON string
		jsonBytes, err := json.Marshal(entry)
		if err == nil {
			log.Println(string(jsonBytes))
		}
	})
}

type Todo struct {
	ID   int    `json:"id"`
	Todo string `json:"todo"`
	Done bool   `json:"done"`
}

func handleGet() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rows, err := Db.Query("SELECT id, todo, done from todo")
		if err != nil {
			log.Printf("Error querying todos: %v", err)
			http.Error(w, "Could not query todos", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		todos := []Todo{}
		for rows.Next() {
			var t Todo
			if err := rows.Scan(&t.ID, &t.Todo, &t.Done); err != nil {
				log.Printf("Error scanning row: %v", err)
				continue
			}
			todos = append(todos, t)
		}

		if err := rows.Err(); err != nil {
			log.Printf("Error during rows iteration: %v", err)
			http.Error(w, "Could not process todos", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(todos); err != nil {
			log.Printf("Error encoding todos JSON: %v", err)
		}
	})
}

func handlePost() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			log.Printf("Error reading request body: %v", err)
			log.Fatal(err)
		}

		todoText := string(body)
		if utf8.RuneCountInString(todoText) > 140 {
			log.Printf("Todo text over 140, skipping write to db")
			http.Error(w, "Could not save todo", http.StatusBadRequest)
			return
		}
		_, err = Db.Exec("INSERT INTO todo (todo, done) VALUES ($1, FALSE)", todoText)
		if err != nil {
			log.Printf("Error inserting into database: %v", err)
			http.Error(w, "Could not save todo", http.StatusInternalServerError)
			return
		}
		Nc.Publish("todos", []byte("created todo"))

		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("Todo added successfully\n"))
	})
}

func handlePut() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "" {
			http.Error(w, "Missing todo id", http.StatusBadRequest)
			return
		}
		if _, err := strconv.ParseInt(id, 10, 64); err != nil {
			http.Error(w, "id is not a number", http.StatusBadRequest)
			return
		}

		res, err := Db.ExecContext(r.Context(), "UPDATE todo SET done = TRUE WHERE id = $1", id)
		if err != nil {
			log.Printf("Error inserting into database: %v", err)
			http.Error(w, "Could not save todo", http.StatusInternalServerError)
			return
		}

		rowsAffected, err := res.RowsAffected()
		if err == nil && rowsAffected == 0 {
			http.Error(w, "Todo not found", http.StatusNotFound)
			return
		}

		Nc.Publish("todos", []byte("updated todo with id: "+id))

		w.WriteHeader(http.StatusOK)
		w.Write([]byte("Todo updated successfully\n"))
	})
}

func connectWithRetry(connStr string) *sql.DB {
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		log.Fatalf("Invalid DB config: %v", err)
	}

	for {
		err = db.Ping()
		if err == nil {
			log.Println("Connected to PostgreSQL!")
			return db
		}
		log.Printf("Waiting for PostgreSQL to be ready (%v)... retrying in 2s", err)
		time.Sleep(2 * time.Second)

	}
}

func healthHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if Db == nil {
			http.Error(w, "Database null", http.StatusInternalServerError)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		if err := Db.PingContext(ctx); err != nil {
			log.Printf("Health check failed: %v", err)
			http.Error(w, "Database not ready", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusOK)
	})
}

func initializeTables(db *sql.DB) error {
	expectedCols := map[string]bool{
		"id":   true,
		"todo": true,
		"done": true,
	}

	rows, err := db.Query(`
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'todo'
	`)
	if err != nil {
		return fmt.Errorf("failed to inspect todo columns: %w", err)
	}
	defer rows.Close()

	foundCols := make(map[string]bool)
	colCount := 0
	columnsMatch := true

	for rows.Next() {
		var colName string
		if err := rows.Scan(&colName); err != nil {
			return fmt.Errorf("failed to scan column name: %w", err)
		}
		colCount++
		foundCols[colName] = true
		if !expectedCols[colName] {
			columnsMatch = false
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating columns: %w", err)
	}

	// If the table exists with extra, missing, or renamed columns, drop it first.
	if colCount > 0 && (!columnsMatch || colCount != len(expectedCols)) {
		if _, err := db.Exec(`DROP TABLE todo`); err != nil {
			return fmt.Errorf("failed to drop mismatched todo table: %w", err)
		}
	}

	createSQL := `
		CREATE TABLE IF NOT EXISTS todo (
			id SERIAL PRIMARY KEY,
			todo TEXT,
			done BOOLEAN
		)
	`
	if _, err := db.Exec(createSQL); err != nil {
		return fmt.Errorf("failed to create todo table: %w", err)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM todo`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count rows in todo table: %w", err)
	}

	if count == 0 {
		if _, err := db.Exec(`INSERT INTO todo (id, todo, done) VALUES (1, 'initial todo', TRUE)`); err != nil {
			return fmt.Errorf("failed to insert initial todo: %w", err)
		}
		// Keep the SERIAL sequence aligned after explicitly inserting id = 1.
		if _, err := db.Exec(`SELECT setval(pg_get_serial_sequence('todo', 'id'), COALESCE((SELECT MAX(id) FROM todo), 1), true)`); err != nil {
			return fmt.Errorf("failed to sync todo id sequence: %w", err)
		}
	}

	return nil
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	dbHost := os.Getenv("DB_HOST")
	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbName := os.Getenv("DB_NAME")

	connStr := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s connect_timeout=5 sslmode=disable",
		dbHost, dbUser, dbPassword, dbName,
	)
	Db = connectWithRetry(connStr)
	defer Db.Close()
	if err := initializeTables(Db); err != nil {
		log.Fatalf("Failed to initialize tables: %v", err)
	}

	nc, err := nats.Connect("nats://my-nats.nats.svc.cluster.local:4222")
	if err != nil {
		log.Fatal("Could not connect to nats")
	}
	Nc = nc
	mux := http.NewServeMux()

	mux.Handle("GET /todo", handleGet())
	mux.Handle("POST /todo", handlePost())
	mux.Handle("GET /health", healthHandler())
	mux.Handle("PUT /todo/{id}", handlePut())

	fmt.Printf("Server started in port: %s\n", port)
	http.ListenAndServe(fmt.Sprintf(":%s", port), SimpleLogger(mux))
}

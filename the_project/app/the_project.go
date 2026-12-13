package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Message struct {
	Text string `json:"text"`
}

var (
	todoUrl       = getTodoUrl()
	imageURL      = getImageUrl()
	downloadMutex sync.Mutex
	lastUpdate    time.Time
	imagePath     = getImagePath()
	broken        = false

	indexTemplate = initTemplates(os.Getenv("INDEX_FILE"))
	errorTemplate = initTemplates(os.Getenv("ERROR_FILE"))
)

func getTodoUrl() string {
	todoUrl := os.Getenv("TODO_URL")
	if todoUrl == "" {
		log.Fatal("TODO_URL missing")
	}
	return todoUrl
}

func getImageUrl() string {
	pictureUrl := os.Getenv("PICTURE_URL")
	if pictureUrl == "" {
		log.Fatal("PICTURE_URL missing")
	}
	return pictureUrl
}

func getImagePath() string {
	if path := os.Getenv("IMAGE_PATH"); path != "" {
		return path
	}
	return "static/image.jpg"
}

func downloadFile(filepath string, url string) (err error) {
	// Create the file
	out, err := os.Create(filepath)
	if err != nil {
		return err
	}
	defer out.Close()

	// Get the data
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Writer the body to file
	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return err
	}

	return nil
}

func refreshImage() {
	downloadMutex.Lock()
	defer downloadMutex.Unlock()

	tmpPath := "static/image_new.jpg"
	if err := downloadFile(tmpPath, imageURL); err == nil {
		_ = os.Remove(imagePath)
		if err := os.Rename(tmpPath, imagePath); err == nil {
			lastUpdate = time.Now()
			fmt.Println("Image refreshed successfully")
		}
	}
}

func filter[T any](ss []T, test func(T) bool) (ret []T) {
	for _, s := range ss {
		if test(s) {
			ret = append(ret, s)
		}
	}
	return
}

func getTodos() []Todo {
	resp, err := http.Get(todoUrl)
	if err != nil {
		log.Fatal(err)
	}

	defer resp.Body.Close()

	var todos []Todo
	if err := json.NewDecoder(resp.Body).Decode(&todos); err != nil {
		log.Printf("Error decoding todos JSON: %v", err)
		return []Todo{}
	}
	return todos
}

func initTemplates(location string) *template.Template {
	var err error
	if location == "" {
		log.Fatalf("%s missing", location)
	}
	tmpl, err := template.ParseFiles(location)
	if err != nil {
		log.Fatal(err)
	}
	return tmpl
}

type Todo struct {
	ID   int    `json:"id"`
	Todo string `json:"todo"`
	Done bool   `json:"done"`
}

type PageData struct {
	Port  string
	Todos []Todo
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	if broken {
		err := errorTemplate.ExecuteTemplate(w, "error.html", nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}

	data := PageData{
		Port:  cmp.Or(os.Getenv("PORT"), "8080"),
		Todos: getTodos(),
	}
	err := indexTemplate.ExecuteTemplate(w, "index.html", data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func startBackgroundRefresh() {

	// Initial download
	go refreshImage()

	// Periodic refresh every 10 minutes
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		for range ticker.C {
			refreshImage()
		}
	}()
}

func SimpleLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Serve the file
		next.ServeHTTP(w, r)

		// Log the result
		log.Printf("%s %s - %v", r.Method, r.URL.Path, time.Since(start))
	})
}

func handleProject() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				log.Printf("Error reading body: %v", err)
				http.Error(w, "Error reading body", http.StatusInternalServerError)
				return
			}
			log.Printf("Forwarding POST request to backend with body: %s", string(body))
			resp, err := http.Post(todoUrl, "text/plain", bytes.NewBuffer(body))
			if err != nil {
				log.Printf("Error forwarding to backend: %v", err)
				http.Error(w, "Error forwarding to backend", http.StatusInternalServerError)
				return
			}
			defer resp.Body.Close()
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func handlePut() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			id := r.PathValue("id")
			if id == "" {
				http.Error(w, "Missing todo id", http.StatusBadRequest)
				return
			}

			targetURL := fmt.Sprintf("%s/%s", strings.TrimRight(todoUrl, "/"), id)
			req, err := http.NewRequestWithContext(r.Context(), http.MethodPut, targetURL, nil)
			if err != nil {
				log.Printf("Error creating request to backend: %v", err)
				http.Error(w, "Error creating request to backend", http.StatusInternalServerError)
				return
			}

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				log.Printf("Error forwarding to backend: %v", err)
				http.Error(w, "Error forwarding to backend", http.StatusInternalServerError)
				return
			}
			defer resp.Body.Close()

			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func breakHandler(w http.ResponseWriter, r *http.Request) {
	log.Println("Breaking the app...")
	broken = true
	w.WriteHeader(http.StatusOK)
}

func healthHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken {
			http.Error(w, "unhealthy", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusOK)
	})
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	appId := uuid.New()

	// Start the background refresh loop
	startBackgroundRefresh()
	http.Handle("/", SimpleLogger(http.HandlerFunc(indexHandler)))
	http.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("./static"))))
	http.Handle("/todo", handleProject())
	http.Handle("/todo/{id}", handlePut())
	http.Handle("/break", http.HandlerFunc(breakHandler))
	http.Handle("/health", healthHandler())

	fmt.Printf("Server started in port: %s with %s\n", port, appId.String())
	http.ListenAndServe(fmt.Sprintf(":%s", port), nil)
}

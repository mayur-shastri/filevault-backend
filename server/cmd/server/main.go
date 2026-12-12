// cmd/server/main.go
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/didip/tollbooth/v6"
	"github.com/didip/tollbooth/v6/limiter"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/joho/godotenv"

	// Your application packages
	"github.com/bhavyajaix/BalkanID-filevault/graph"
	"github.com/bhavyajaix/BalkanID-filevault/graph/generated"
	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/file"
	"github.com/bhavyajaix/BalkanID-filevault/internal/folders"
	"github.com/bhavyajaix/BalkanID-filevault/internal/middleware"
	"github.com/bhavyajaix/BalkanID-filevault/internal/permission"
	"github.com/bhavyajaix/BalkanID-filevault/internal/search"
	"github.com/bhavyajaix/BalkanID-filevault/internal/share"
	"github.com/bhavyajaix/BalkanID-filevault/internal/tag"
	"github.com/bhavyajaix/BalkanID-filevault/internal/user"
)

const defaultPort = "4007"

func createRateLimiter() func(http.Handler) http.Handler {
	// 10 req/s with burst headroom for GraphQL pages that fire several
	// queries at once.
	return newRateLimiter(10, 20, 1)
}

// newRateLimiter builds the HTTP rate limiter. The X-Forwarded-For index is
// counted from behind: production sits behind two proxies (edge, then the
// app's own Caddy), so index 1 selects the real client IP while a lone
// entry safely clamps to itself. tollbooth already keys by X-Forwarded-For
// first, so each client gets its own bucket.
func newRateLimiter(max float64, burst int, xffIndexFromBehind int) func(http.Handler) http.Handler {
	lmt := tollbooth.NewLimiter(max, &limiter.ExpirableOptions{DefaultExpirationTTL: time.Hour})
	lmt.SetBurst(burst)
	lmt.SetForwardedForIndexFromBehind(xffIndexFromBehind)

	lmt.SetMessage("You have reached the maximum request limit.")
	lmt.SetStatusCode(http.StatusTooManyRequests)

	// Return a function that satisfies the middleware interface.
	return func(next http.Handler) http.Handler {
		// tollbooth.LimitHandler serves the 429 response if the limit is exceeded,
		// otherwise, it calls the 'next' handler in the chain.
		return tollbooth.LimitHandler(lmt, next)
	}
}

func main() {
	// Load .env file
	if err := godotenv.Load(); err != nil {
		log.Println("Note: .env file not found, loading from environment")
	}

	// Set up port
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	// --- Dependency Injection Setup ---

	// 1. Initialize Database connection
	db := database.Connect()

	// 2. Run Migrations
	database.Migrate(db)

	storagePath := os.Getenv("FILEVAULT_STORAGE_PATH")
	if storagePath == "" {
		storagePath = "./testuploads"
		log.Printf("FILEVAULT_STORAGE_PATH not set, using default: %s", storagePath)
	}

	if err := os.MkdirAll(storagePath, os.ModePerm); err != nil {
		log.Fatalf("could not create storage directory: %v", err)
	}

	// 3. Initialize Layers (Repository -> Service)
	userRepo := user.NewRepository(db)
	userService := user.NewService(userRepo)
	fileRepo := file.NewRepository(db)
	permissionRepo := permission.NewRepository(db)
	foldersRepo := folders.NewRepository(db)
	fileService := file.NewService(fileRepo, userRepo, db, storagePath, permissionRepo)
	foldersService := folders.NewService(foldersRepo, permissionRepo, fileService)
	permissionService := permission.NewService(permissionRepo, foldersRepo, userRepo)
	shareRepo := share.NewRepository(db)
	shareService := share.NewService(shareRepo, foldersRepo, fileRepo, db)
	tagRepo := tag.NewTagRepository(db)
	tagService := tag.NewTagService(tagRepo, permissionRepo)
	searchRepo := search.NewSearchRepository(db)
	searchService := search.NewSearchService(searchRepo)
	// 4. Inject Dependencies into the Resolver
	// The resolver now has access to the user service.
	resolver := &graph.Resolver{
		DB:                db, // Keep DB for other features you'll build
		UserService:       userService,
		FileService:       fileService,
		FolderService:     foldersService,
		PermissionService: permissionService,
		ShareService:      shareService,
		TagService:        tagService,
		SearchService:     searchService,
	}

	// --- Server Setup ---

	router := chi.NewRouter()

	corsMiddleware := cors.New(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type"},
		AllowCredentials: true,
	})
	router.Use(corsMiddleware.Handler)

	router.Use(createRateLimiter())

	// Unauthenticated liveness probe for the orchestrator and CI.
	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	srv := handler.NewDefaultServer(generated.NewExecutableSchema(generated.Config{Resolvers: resolver}))
	authedSrv := middleware.AuthMiddleware(srv)

	// Playground lives off-root so the reverse proxy can serve the SPA at /.
	router.Handle("/playground", playground.Handler("GraphQL playground", "/query"))
	router.Handle("/query", authedSrv)

	router.Get("/download/{resourceID}", func(w http.ResponseWriter, r *http.Request) {
		middleware.AuthMiddleware(file.DownloadFileHandler(db, permissionRepo)).ServeHTTP(w, r)
	})

	log.Printf("connect to http://localhost:%s/playground for GraphQL playground", port)
	log.Fatal(http.ListenAndServe(":"+port, router))
}

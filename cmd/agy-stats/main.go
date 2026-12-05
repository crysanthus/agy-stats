package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"agy-stats/internal/server"
	"agy-stats/internal/store"
	"agy-stats/internal/watcher"
)

func main() {
	defaultDir := ""
	if home, err := os.UserHomeDir(); err == nil {
		defaultDir = filepath.Join(home, ".gemini", "antigravity")
	}

	dataDir := flag.String("data-dir", defaultDir, "Path to Antigravity data directory")
	addr := flag.String("addr", "127.0.0.1:7331", "HTTP listen address")
	once := flag.Bool("once", false, "Print a one-shot summary to stdout and exit")
	openTab := flag.Bool("open", true, "Open the dashboard in the default browser on startup")
	autoExit := flag.Bool("auto-exit", true, "Automatically exit when the last browser tab closes")
	exitGrace := flag.Duration("exit-grace", 5*time.Second, "Grace period after the last browser tab closes before exiting")
	flag.Parse()

	if *dataDir == "" {
		log.Fatal("could not determine --data-dir; please specify it explicitly")
	}

	st, err := store.New(*dataDir)
	if err != nil {
		log.Fatalf("load store from %s: %v", *dataDir, err)
	}

	if *once {
		printSummaryOnce(st)
		return
	}

	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	w, err := watcher.New(*dataDir, st)
	if err != nil {
		log.Fatalf("start watcher: %v", err)
	}
	go w.Run(ctx)

	srv, err := server.New(st)
	if err != nil {
		log.Fatalf("init server: %v", err)
	}

	autoExitDesc := "off"
	if *autoExit {
		autoExitDesc = exitGrace.String()
		srv.SetIdleExit(*exitGrace, func() {
			log.Printf("no browser tabs connected for %s; shutting down", *exitGrace)
			cancel()
		})
	}

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancelShutdown()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}
	url := browseURL(ln.Addr().String())

	log.Printf("agy-stats listening on %s (watching %s, auto-exit: %s)", url, *dataDir, autoExitDesc)
	if *openTab {
		go func() {
			if err := openBrowser(url); err != nil {
				log.Printf("could not open browser (%v); open %s manually", err, url)
			}
		}()
	}

	if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server: %v", err)
	}
}

func browseURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://" + listenAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, port))
}

func browserCommand(goos, url string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{url}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		return "xdg-open", []string{url}
	}
}

func openBrowser(url string) error {
	name, args := browserCommand(runtime.GOOS, url)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func printSummaryOnce(st *store.Store) {
	sum := st.GetSummary(store.FilterParams{Range: "all"})
	fmt.Printf("agy-stats summary (conversations: %d, active: %d, 5m rate: %.0f tok/m)\n\n",
		sum.Conversations, sum.Live.ActiveCount, sum.Live.TokensPerMin5m)

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WINDOW\tTOTAL\tFRESH INPUT\tCACHE READ\tOUTPUT\tCACHE HIT\tSTEPS")
	for _, w := range sum.RollingWindows {
		t := w.Tokens
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%.1f%%\t%d\n",
			w.Label, fmtTok(t.TotalTokens), fmtTok(t.InputTokens),
			fmtTok(t.CacheReadTokens), fmtTok(t.OutputTokens), t.CacheHitRate*100, t.Steps)
	}
	_ = tw.Flush()

	if len(sum.BySurface) > 0 {
		fmt.Println("\nBY SURFACE")
		tw = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "SURFACE\tTOTAL\tFRESH INPUT\tCACHE READ\tOUTPUT\tCONVS")
		for _, s := range sum.BySurface {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n",
				s.Label, fmtTok(s.Tokens.TotalTokens), fmtTok(s.Tokens.InputTokens),
				fmtTok(s.Tokens.CacheReadTokens), fmtTok(s.Tokens.OutputTokens), s.Conversations)
		}
		_ = tw.Flush()
	}

	if len(sum.ByModel) > 0 {
		fmt.Println("\nTOP MODELS")
		tw = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "MODEL\tTOTAL\tFRESH INPUT\tCACHE READ\tOUTPUT\tSTEPS")
		for i, m := range sum.ByModel {
			if i >= 8 {
				break
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n",
				m.Label, fmtTok(m.Tokens.TotalTokens), fmtTok(m.Tokens.InputTokens),
				fmtTok(m.Tokens.CacheReadTokens), fmtTok(m.Tokens.OutputTokens), m.Tokens.Steps)
		}
		_ = tw.Flush()
	}

	if len(sum.TopTools) > 0 {
		fmt.Println("\nTOP TOOLS (BY CONTEXT BLOAT)")
		tw = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "TOOL\tCALLS\tSTEPS\tCONTEXT BLOAT\tAVG/CALL")
		for _, t := range sum.TopTools {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\n",
				t.Name, t.Calls, t.Steps, fmtTok(t.ContextBloat), fmtTok(int64(t.AvgBloatPerCall)))
		}
		_ = tw.Flush()
	}
}

func fmtTok(n int64) string {
	neg := ""
	if n < 0 {
		neg = "-"
		n = -n
	}
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%s%.2fB", neg, float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%s%.2fM", neg, float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%s%.1fK", neg, float64(n)/1e3)
	default:
		return strings.TrimSpace(fmt.Sprintf("%s%d", neg, n))
	}
}

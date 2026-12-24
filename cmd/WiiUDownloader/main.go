package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	glib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

const (
	NETWORK_DIAL_TIMEOUT         = 30 * time.Second
	NETWORK_DIAL_KEEP_ALIVE      = 30 * time.Second
	FALLBACK_DNS_DIAL_TIMEOUT    = 10 * time.Second
	HTTP_MAX_IDLE_CONNS          = 100
	HTTP_MAX_IDLE_CONNS_PER_HOST = 100
	HTTP_MAX_CONNS_PER_HOST      = 100
	HTTP_IDLE_CONN_TIMEOUT       = 90 * time.Second
	HTTP_TLS_HANDSHAKE_TIMEOUT   = 10 * time.Second
	HTTP_RESPONSE_HEADER_TIMEOUT = 10 * time.Second
	HTTP_EXPECT_CONTINUE_TIMEOUT = 1 * time.Second
	// Used only as DNS fallback when system resolver fails.
	FALLBACK_DNS_RESOLVER_ENDPOINT = "1.1.1.1:53"
)

const (
	APP_NAME            = "WiiUDownloader"
	APP_VERSION         = "3.4"
	WINDOW_TITLE_PREFIX = APP_NAME + " - "
	// Must match the Flatpak app id: a sandbox only lets the app own its own name.
	APP_ID = "io.github.xpl0itu.wiiudownloader"
)

func main() {
	if importPath, ok, err := parseImportDBArg(os.Args[1:]); ok {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := importTitleDatabase(importPath); err != nil {
			fmt.Fprintf(os.Stderr, "error importing title database: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if importPath, ok, err := parseImportVCArg(os.Args[1:]); ok {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := importVCPlatforms(importPath); err != nil {
			fmt.Fprintf(os.Stderr, "error importing VC platform table: %v\n", err)
			os.Exit(1)
		}
		return
	}

	defer func() {
		if failure := recover(); failure != nil {
			fmt.Fprintf(os.Stderr, "fatal: %v\n%s\n", failure, debug.Stack())
			showNativeFatalMessage(WINDOW_TITLE_PREFIX+"Could not start",
				fmt.Sprintf("The app stopped unexpectedly:\n\n%v", failure))
			os.Exit(2)
		}
	}()

	runtime.LockOSThread()
	runtime.GOMAXPROCS(runtime.NumCPU())

	config, configErr := loadConfig()
	if config == nil {
		config = getDefaultConfig()
	}

	if err := loadTitleDatabase(); err != nil && !os.IsNotExist(err) {
		log.Printf("error loading title database: %v", err)
	}

	if err := loadVCPlatforms(); err != nil && !os.IsNotExist(err) {
		log.Printf("error loading VC platform table: %v", err)
	}

	configureMacOSEnvironment()
	enableRendererFallback()
	// adw.Init also initializes GTK; it must run before any widget is built.
	adw.Init()

	setDarkTheme(config.DarkMode)
	installAppIcon()

	if os.Getenv("WIIU_UI_SMOKE") != "" {
		os.Exit(runUISmoke())
	}
	if os.Getenv("WIIU_UI_BENCH") != "" {
		os.Exit(runUIBench())
	}
	if os.Getenv("WIIU_UI_STRESS") != "" {
		os.Exit(runUIStress())
	}

	app := adw.NewApplication(APP_ID, gio.ApplicationDefaultFlags)

	if runtime.GOOS == "darwin" {
		quitAction := gio.NewSimpleAction("quit", nil)
		quitAction.ConnectActivate(func(*glib.Variant) {
			app.Quit()
		})
		app.AddAction(quitAction)
		app.SetAccelsForAction("app.quit", []string{"<Primary>q"})
	}

	client := buildHTTPClient()
	if configErr != nil {
		log.Printf("error loading config: %v", configErr)
		uiIdleAdd(func() {
			showAlert(nil, WINDOW_TITLE_PREFIX+"Configuration Warning",
				fmt.Sprintf("Error loading config: %v\n\nStarting with default settings.", configErr))
		})
	}

	win := NewMainWindow(client, config)
	config.saveConfigCallback = func() {
		uiIdleAdd(func() {
			win.applyConfig(config)
		})
	}

	app.ConnectActivate(func() {
		if !config.DidInitialSetup {
			assistant, err := NewInitialSetupAssistantWindow(config)
			if err != nil {
				showFatalDialogAndLog("Error creating setup assistant", err)
				return
			}
			assistant.SetPostSetupCallback(func() {
				showMainWindow(&app.Application, win)
			})
			app.AddWindow(assistant.window)
			fitWindowToMonitorBeforeShow(assistant.window)
			watchFirstFrames(assistant.window)
			if win.window != nil {
				win.window.SetVisible(false)
			}
			return
		}

		showMainWindow(&app.Application, win)
	})

	app.Run(os.Args)
}

func configureMacOSEnvironment() {
	if runtime.GOOS != "darwin" {
		return
	}
	execPath, err := os.Executable()
	if err != nil {
		log.Printf("error getting executable path: %v", err)
		return
	}
	if filepath.Base(filepath.Dir(execPath)) != "MacOS" {
		return
	}

	bundlePath := filepath.Dir(filepath.Dir(execPath))
	os.Unsetenv("DYLD_LIBRARY_PATH")
	os.Unsetenv("DYLD_FALLBACK_LIBRARY_PATH")
	os.Unsetenv("DYLD_INSERT_LIBRARIES")
	os.Unsetenv("PKG_CONFIG_PATH")

	glibPath := filepath.Join(bundlePath, "Resources", "share", "glib-2.0", "schemas")
	if _, err := os.Stat(glibPath); err == nil {
		os.Setenv("GSETTINGS_SCHEMA_DIR", glibPath)
	}

	loaderDir := filepath.Join(bundlePath, "MacOS", "lib", "gdkpixbuf_loaders")
	if _, err := os.Stat(loaderDir); err == nil {
		os.Setenv("GDK_PIXBUF_MODULE_DIR", loaderDir)
		if cacheOrig, ok := bundledLoadersCachePath(bundlePath); ok {
			if cachePath, err := rewriteLoadersCachePaths(cacheOrig, loaderDir); err == nil {
				os.Setenv("GDK_PIXBUF_MODULE_FILE", cachePath)
				log.Printf("Set GDK_PIXBUF_MODULE_FILE to rewritten bundle cache %s", cachePath)
			} else {
				log.Printf("loaders.cache rewrite failed: %v; falling back to runtime generation from %s", err, loaderDir)
				regenerateLoadersCache(loaderDir)
			}
		} else {
			log.Printf("Bundled loaders cache not found, falling back to runtime generation from %s", loaderDir)
			regenerateLoadersCache(loaderDir)
		}
	} else {
		log.Printf("LoaderDir not found: %s", loaderDir)
	}

	gioModPath := filepath.Join(bundlePath, "MacOS", "lib", "gio-modules")
	os.Setenv("GIO_MODULE_DIR", gioModPath)
	os.Setenv("GIO_EXTRA_MODULES", gioModPath)

	sharePath := filepath.Join(bundlePath, "Resources", "share")
	if _, err := os.Stat(sharePath); err == nil {
		// Prepend, never replace: XDG_DATA_DIRS is a list, and dropping the
		// system entries makes everything resolved from them (including a
		// user-selected system icon theme) invisible inside the app. When
		// the variable is unset, the XDG default still has to be spelled
		// out, because setting the variable at all suppresses it.
		dataDirs := sharePath
		if existing := os.Getenv("XDG_DATA_DIRS"); existing != "" {
			dataDirs += ":" + existing
		} else {
			dataDirs += ":/usr/local/share:/usr/share"
		}
		os.Setenv("XDG_DATA_DIRS", dataDirs)
	}
}

func buildHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialer := &net.Dialer{Timeout: NETWORK_DIAL_TIMEOUT, KeepAlive: NETWORK_DIAL_KEEP_ALIVE}
				conn, err := dialer.DialContext(ctx, network, addr)
				if err == nil {
					return conn, nil
				}
				if !strings.Contains(err.Error(), "no such host") && !strings.Contains(err.Error(), "lookup") {
					return nil, err
				}
				log.Printf("DNS lookup failed for %s, retrying with 1.1.1.1...", addr)
				resolver := &net.Resolver{
					PreferGo: true,
					Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
						d := net.Dialer{Timeout: FALLBACK_DNS_DIAL_TIMEOUT}
						return d.DialContext(ctx, "udp", FALLBACK_DNS_RESOLVER_ENDPOINT)
					},
				}
				host, port, splitErr := net.SplitHostPort(addr)
				if splitErr != nil {
					return nil, err
				}
				ips, lookupErr := resolver.LookupIPAddr(ctx, host)
				if lookupErr != nil {
					log.Printf("fallback DNS lookup failed: %v", lookupErr)
					return nil, err
				}
				if len(ips) == 0 {
					return nil, err
				}
				targetAddr := net.JoinHostPort(ips[0].String(), port)
				return dialer.DialContext(ctx, network, targetAddr)
			},
			MaxIdleConns:          HTTP_MAX_IDLE_CONNS,
			MaxIdleConnsPerHost:   HTTP_MAX_IDLE_CONNS_PER_HOST,
			MaxConnsPerHost:       HTTP_MAX_CONNS_PER_HOST,
			IdleConnTimeout:       HTTP_IDLE_CONN_TIMEOUT,
			TLSHandshakeTimeout:   HTTP_TLS_HANDSHAKE_TIMEOUT,
			ResponseHeaderTimeout: HTTP_RESPONSE_HEADER_TIMEOUT,
			ExpectContinueTimeout: HTTP_EXPECT_CONTINUE_TIMEOUT,
		},
	}
}

func showMainWindow(app *gtk.Application, win *MainWindow) {
	win.SetApplicationForGTKWindow(app)
	win.BuildUI()
	app.AddWindow(win.window)
	if win.window != nil {
		fitWindowToMonitorBeforeShow(win.window)
		if !win.showDonationBar {
			win.setDonationBarVisible(false)
		}
		fitWindowToMonitor(win.window)
		watchFirstFrames(win.window)
		win.PostShowInit()
		win.restorePersistedQueue()
	}
}

func showFatalDialogAndLog(prefix string, err error) {
	log.Printf("%s: %v", prefix, err)
	showAlert(nil, WINDOW_TITLE_PREFIX+"Error",
		fmt.Sprintf("%s: %v", prefix, err))
}

func bundledLoadersCachePath(bundlePath string) (string, bool) {
	cachePath := filepath.Join(bundlePath, "Resources", "loaders.cache")
	// An empty cache is not a usable cache; treating it as missing lets the
	// runtime regeneration fallback run instead of loading zero loaders.
	if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 {
		return cachePath, true
	}
	return "", false
}

func bundledAdwaitaSymbolicIconPath(bundlePath, category, iconName string) (string, bool) {
	iconPath := filepath.Join(bundlePath, "Resources", "share", "icons", "Adwaita", "symbolic", category, iconName)
	if _, err := os.Stat(iconPath); err == nil {
		return iconPath, true
	}
	return "", false
}

func rewriteLoadersCachePaths(cacheOrig, runtimeLoaderDir string) (string, error) {
	data, err := os.ReadFile(cacheOrig)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "\"") && strings.HasSuffix(trimmed, ".so\"") {
			soName := filepath.Base(strings.Trim(trimmed, "\""))
			lines[i] = "\"" + filepath.Join(runtimeLoaderDir, soName) + "\""
		}
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	// The cache dir may not exist yet on a first run (a fresh profile has
	// no ~/Library/Caches); CreateTemp does not create it.
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	cachePath := filepath.Join(cacheDir, "wiiu-loaders.cache")
	// Write to a temp file then atomically rename so a second concurrent
	// launch of the app can't leave readers with a torn cache.
	tmp, err := os.CreateTemp(cacheDir, "wiiu-loaders.cache.*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer func() {
		// If we never made it to the rename, clean up the dangling temp.
		if _, statErr := os.Stat(tmpPath); statErr == nil {
			os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write([]byte(strings.Join(lines, "\n"))); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		return "", err
	}
	// CreateTemp's default mode is 0600; restore 0644 to match prior behavior.
	if err := os.Chmod(cachePath, 0o644); err != nil {
		return "", err
	}
	return cachePath, nil
}

func regenerateLoadersCache(loaderDir string) {
	cacheDir, _ := os.UserCacheDir()
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		log.Printf("Failed to write regenerated cache: %v", err)
		return
	}
	cachePath := filepath.Join(cacheDir, "wiiu-loaders.cache")
	loaders, _ := filepath.Glob(filepath.Join(loaderDir, "*.so"))
	cacheData := buildLoadersCache(loaders)
	// Temp file + rename, like the rewrite path: a direct write lets two
	// concurrent launches tear the shared cache.
	tmp, err := os.CreateTemp(cacheDir, "wiiu-loaders.cache.*")
	if err != nil {
		log.Printf("Failed to write regenerated cache: %v", err)
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(cacheData); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		log.Printf("Failed to write regenerated cache: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		log.Printf("Failed to write regenerated cache: %v", err)
		return
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		os.Remove(tmpPath)
		log.Printf("Failed to write regenerated cache: %v", err)
		return
	}
	os.Chmod(cachePath, 0o644)
	os.Setenv("GDK_PIXBUF_MODULE_FILE", cachePath)
	log.Printf("Set GDK_PIXBUF_MODULE_FILE to regenerated %s", cachePath)
}

func buildLoadersCache(loaders []string) []byte {
	var cache bytes.Buffer
	cache.WriteString("# GdkPixbuf Image Loader Modules\n# Automatically generated\n\n")
	for _, loader := range loaders {
		filename := filepath.Base(loader)
		entry := getLoaderEntry(filename, loader)
		if entry == "" {
			continue
		}
		cache.WriteString(entry)
		cache.WriteString("\n")
	}
	return cache.Bytes()
}

func getLoaderEntry(filename, path string) string {
	switch {
	case strings.Contains(filename, "svg"):
		return fmt.Sprintf("%q\n\"svg\" 6 \"gdk-pixbuf\" \"Scalable Vector Graphics\" \"LGPL\"\n\"image/svg+xml\" \"image/svg\" \"image/svg-xml\" \"image/vnd.adobe.svg+xml\" \"text/xml-svg\" \"image/svg+xml-compressed\" \"\"\n\"svg\" \"svgz\" \"svg.gz\" \"\"\n\" <svg\" \"*    \" 100\n\" <!DOCTYPE svg\" \"*             \" 100", path)
	case strings.Contains(filename, "bmp"):
		return fmt.Sprintf("%q\n\"bmp\" 5 \"gdk-pixbuf\" \"BMP\" \"LGPL\"\n\"image/bmp\" \"image/x-bmp\" \"image/x-MS-bmp\" \"\"\n\"bmp\" \"\"\n\"BM\" \"\" 100", path)
	case strings.Contains(filename, "gif"):
		return fmt.Sprintf("%q\n\"gif\" 4 \"gdk-pixbuf\" \"GIF\" \"LGPL\"\n\"image/gif\" \"\"\n\"gif\" \"\"\n\"GIF8\" \"\" 100", path)
	case strings.Contains(filename, "ico"):
		return fmt.Sprintf("%q\n\"ico\" 5 \"gdk-pixbuf\" \"Windows icon\" \"LGPL\"\n\"image/x-icon\" \"image/x-ico\" \"image/x-win-bitmap\" \"image/vnd.microsoft.icon\" \"application/ico\" \"image/ico\" \"image/icon\" \"text/ico\" \"\"\n\"ico\" \"cur\" \"\"\n\"  \\001   \" \"zz znz\" 100\n\"  \\002   \" \"zz znz\" 100", path)
	default:
		return ""
	}
}

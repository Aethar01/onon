package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	_ "embed"

	"onon/internal/config"
	"onon/internal/instance"
	"onon/internal/remote"
	"onon/internal/update"
	"onon/internal/viewer"
)

//go:embed assets/onon.bmp
var iconBMP []byte

func main() {
	// ssh runs onon as its askpass to ask a question in the window that
	// started it.
	if code, ok := remote.RunAskpass(); ok {
		os.Exit(code)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var cfgPath string
	var printVersion bool
	var verbose bool
	var noPlugins bool
	var noConfig bool
	var unique bool
	var newTab bool
	var blank bool
	var gotoSpec string
	var command string
	flag.StringVar(&cfgPath, "config", "", "path to config.lua")
	flag.BoolVar(&printVersion, "v", false, "print version")
	flag.BoolVar(&verbose, "V", false, "enable verbose logging")
	flag.BoolVar(&noPlugins, "no-plugins", false, "disable Lua plugin loading")
	flag.BoolVar(&noConfig, "no-config", false, "start from built-in defaults, ignoring configuration files")
	flag.BoolVar(&unique, "unique", false, "reuse the window already showing this document, if there is one")
	flag.BoolVar(&newTab, "tab", false, "open the documents in new tabs of the window focused last; with --unique, show the tab that has it open instead")
	flag.BoolVar(&blank, "blank", false, "open a window with no document, rather than the one or the tabs open last")
	flag.StringVar(&gotoSpec, "goto", "", "open at PAGE, or at X:Y points from the top-left corner of PAGE")
	flag.StringVar(&command, "command", "", "run a viewer command, as typed after ':'")
	flag.Parse()

	if printVersion {
		fmt.Println(config.Version)
		return nil
	}

	// An onon that quit to be updated leaves what it had open, and the flags
	// it had, for the new version, which is started without any.
	var resume update.Resume
	if flag.NFlag() == 0 && flag.NArg() == 0 {
		if r, ok := update.TakeResume(); ok {
			if err := flag.CommandLine.Parse(r.Args); err != nil {
				return err
			}
			resume = r
			// The installer that started this one may not have ended yet.
			time.AfterFunc(time.Minute, func() { update.CleanUp() })
		}
	}

	if noConfig && cfgPath != "" {
		return fmt.Errorf("--no-config and --config are contradictory; pass only one")
	}
	config.MigrateLegacyDirs() // before anything opens the session database

	target, err := instance.ParseTarget(gotoSpec)
	if err != nil {
		return err
	}
	// A --goto page is where the document should open, so it takes the place of
	// the old --page flag and likewise overrides a remembered session position.
	startPage := 1
	pageSet := target != nil
	if pageSet {
		startPage = target.Page
	}

	var docPath string
	var restoreTabs config.WindowTabs
	// named is whether the document was named, on the command line or by
	// the system, rather than remembered from the last session.
	named := flag.NArg() > 0
	// alongside are the documents named after the first, which --goto and
	// --command are for.
	var alongside []instance.Document
	// Arguments of which one may be a scheme from config.lua, such as
	// arxiv:id, wait until the configuration that would register it is
	// loaded.
	schemeArgs := slices.ContainsFunc(flag.Args(), mayBeScheme)
	if flag.NArg() == 0 {
		// Finder sends the documents to open in an Apple Event, not as
		// arguments.
		if launched := viewer.LaunchDocuments(verbose); len(launched) > 0 {
			docPath = config.AbsoluteDocumentPath(launched[0])
			for _, path := range launched[1:] {
				alongside = append(alongside, instance.Document{Path: config.AbsoluteDocumentPath(path)})
			}
			named = true
			resume.Windows = nil
		} else if len(resume.Windows) > 0 {
			if tabs := resume.Windows[0]; len(tabs.Paths) > 0 {
				restoreTabs = tabs
				docPath = tabs.Paths[tabs.Active]
				if session, ok := config.GetDocumentSession(docPath); ok {
					startPage = session.Page + 1
				}
			}
		} else if newTab || blank {
			// A blank tab or window.
		} else if tabs, ok := config.LastWindowTabs(); ok {
			// The window that closed last had several tabs; restore_tabs,
			// once the configuration is loaded, says whether to open them
			// all. The one it showed opens either way.
			restoreTabs = tabs
			docPath = tabs.Paths[tabs.Active]
			if session, ok := config.GetDocumentSession(docPath); !pageSet && ok {
				startPage = session.Page + 1
			}
		} else if recent := config.RecentFiles(1); len(recent) > 0 {
			docPath = recent[0]
			if session, ok := config.GetDocumentSession(docPath); !pageSet && ok {
				startPage = session.Page + 1
			}
		}
	} else if !schemeArgs {
		documents, err := documentArgs(flag.Args(), nil)
		if err != nil {
			return err
		}
		docPath, alongside = documents[0].Path, documents[1:]
		startPage, pageSet, target = fragmentPage(documents[0].Page, startPage, pageSet, target)
	}
	if verbose {
		log.Printf("verbose logging enabled")
		log.Printf("startup config=%q page=%d doc=%q", cfgPath, startPage, docPath)
	}

	// With --unique, a tab already showing this document does the work and
	// this process exits. --tab opens the document in a new tab of the
	// window focused last, even when another tab shows it.
	handOff := func() (bool, error) {
		if unique {
			alongside = slices.DeleteFunc(alongside, func(d instance.Document) bool { return runningInstanceShows(d.Path) })
			if docPath != "" {
				handled, err := handOffToRunningInstance(docPath, target, alongside, command)
				if handled && verbose {
					log.Printf("handed %q to the running instance", remote.Display(docPath))
				}
				if handled || err != nil {
					return handled, err
				}
			}
		}
		// On macOS one process opens every window, so that the system can
		// gather them into tabs: a document named on the command line goes
		// to the running onon, as one Finder sends does.
		request := "open-tab"
		switch {
		case newTab:
		case runtime.GOOS == "darwin" && named:
			if handled, err := handOffToRunningInstance(docPath, target, alongside, command); handled || err != nil {
				return handled, err
			}
			request = "open-document"
		default:
			return false, nil
		}
		handled, err := handOffToLastWindow(request, docPath, target, alongside, command)
		if handled && verbose {
			log.Printf("opened %q in a new tab of the running window", remote.Display(docPath))
		}
		return handled, err
	}
	if handled, err := handOff(); handled || err != nil {
		return err
	}

	runtime, err := config.OpenWithOptions(cfgPath, docPath, config.OpenOptions{
		Verbose:   verbose,
		NoPlugins: noPlugins,
		NoConfig:  noConfig,
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	defer runtime.Close()
	if schemeArgs {
		documents, err := documentArgs(flag.Args(), runtime)
		if err != nil {
			return err
		}
		docPath, alongside = documents[0].Path, documents[1:]
		startPage, pageSet, target = fragmentPage(documents[0].Page, startPage, pageSet, target)
		if verbose {
			log.Printf("resolved %q to %q", flag.Arg(0), remote.Display(docPath))
		}
		if handled, err := handOff(); handled || err != nil {
			return err
		}
		if runtime.ReadDocumentDuringLoad() {
			if err := runtime.SetDocument(docPath); err != nil {
				return fmt.Errorf("load config: %w", err)
			}
		} else {
			runtime.SetActiveDocument(docPath, 0)
		}
	}
	defer config.CloseSessionDatabase() // after the viewer saves its session
	defer remote.Close()                // ends any SSH connections

	app, err := viewer.New(docPath, runtime, startPage-1, iconBMP, viewer.NewOptions{Verbose: verbose, StartPageExplicit: pageSet, LaunchArgs: launchArgs(), RestoreTabs: restoreTabs, Resume: resume.Windows, Alongside: alongside, DeferFontLoad: true})
	if err != nil {
		return fmt.Errorf("start viewer: %w", err)
	}
	defer app.Close()
	// This window answers for whichever document it is showing.
	app.EnableSingleInstance()
	defer app.CloseInstanceServer()
	// Only a point needs a deferred jump; a bare page is already the start page.
	if target != nil && target.HasPoint {
		app.QueueStartupJump(target.Page, target.X, target.Y, target.HasPoint)
	}
	// No window was showing this document, so this process runs the command
	// itself once its plugins are ready.
	app.QueueStartupCommand(command)

	return app.Run()
}

// handOffToAddress pings address, sends the primary request (kind + docPath +
// optional target, and the documents to open alongside), and then sends an
// optional :command. It reports whether a live instance accepted the handoff.
func handOffToAddress(address, kind, docPath string, target *instance.Request, alongside []instance.Document, command, errLabel string) (bool, error) {
	if _, err := instance.Send(address, instance.Request{Command: "ping"}); err != nil {
		return false, nil
	}
	request := instance.Request{Command: kind, Path: docPath, More: alongside}
	if target != nil {
		request.Page, request.X, request.Y, request.HasPoint = target.Page, target.X, target.Y, target.HasPoint
	}
	if _, err := instance.Send(address, request); err != nil {
		return false, fmt.Errorf("%s: %w", errLabel, err)
	}
	// The command runs after the open so it acts on the requested document.
	if command != "" {
		if _, err := instance.Send(address, instance.Request{Command: "run", Text: command}); err != nil {
			return false, fmt.Errorf("run %q: %w", command, err)
		}
	}
	return true, nil
}

// handOffToRunningInstance asks the window already showing docPath to do the
// work. It reports whether the request was accepted; no such window is not an
// error, since the caller then opens one.
func handOffToRunningInstance(docPath string, target *instance.Request, alongside []instance.Document, command string) (bool, error) {
	address, err := instance.AddressFor(docPath)
	if err != nil {
		return false, nil
	}
	return handOffToAddress(address, "open", docPath, target, alongside, command, "hand off to running onon")
}

// runningInstanceShows reports whether a running onon has docPath open.
func runningInstanceShows(docPath string) bool {
	address, err := instance.AddressFor(docPath)
	if err != nil {
		return false
	}
	_, err = instance.Send(address, instance.Request{Command: "ping"})
	return err == nil
}

// handOffToLastWindow asks the window focused last to open docPath, with
// the request named by kind: in a new tab, or an empty tab with none, for
// "open-tab"; as a document the system sends for "open-document". It then
// runs command there. A window whose
// process loaded another configuration, from other flags, is not asked.
func handOffToLastWindow(kind, docPath string, target *instance.Request, alongside []instance.Document, command string) (bool, error) {
	last, ok := instance.ReadLastWindow()
	if !ok || !last.SameArgs(launchArgs()) {
		return false, nil
	}
	return handOffToAddress(last.Address, kind, docPath, target, alongside, command, "open in a tab of the running onon")
}

// launchArgs returns the flags set for this process that a new window's
// process should share, so it loads the same configuration.
func launchArgs() []string {
	var args []string
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config", "no-config", "no-plugins", "V":
			args = append(args, "-"+f.Name+"="+f.Value.String())
		}
	})
	return args
}

// mayBeScheme reports whether arg could start with a scheme registered in
// config.lua: name:rest, where name is not a built-in scheme and arg is not
// a local file. scp-style host:path looks the same, and is told apart once
// the configuration is loaded.
func mayBeScheme(arg string) bool {
	name, _, ok := strings.Cut(arg, ":")
	if !ok || len(name) < 2 || strings.ContainsAny(name, `/\@[`) || remote.IsBuiltinScheme(name) {
		return false
	}
	_, err := os.Lstat(arg)
	return err != nil
}

// documentArgs resolves the document arguments as documentArg does each.
func documentArgs(args []string, rt *config.Runtime) ([]instance.Document, error) {
	documents := make([]instance.Document, len(args))
	for i, arg := range args {
		path, page, err := documentArg(arg, rt)
		if err != nil {
			return nil, err
		}
		documents[i] = instance.Document{Path: path, Page: page}
	}
	return documents, nil
}

// documentArg resolves a document argument: through a scheme registered in
// rt's configuration, if any, then taking off a #page=N, which it returns.
func documentArg(arg string, rt *config.Runtime) (string, int, error) {
	arg, _, err := rt.ResolveScheme(arg)
	if err != nil {
		return "", 0, err
	}
	arg, page := remote.PageFragment(arg)
	path, err := explicitDocumentPath(arg)
	return path, page, err
}

// fragmentPage starts at a #page=N page unless --goto gave a page.
func fragmentPage(page, startPage int, pageSet bool, target *instance.Request) (int, bool, *instance.Request) {
	if page == 0 || pageSet {
		return startPage, pageSet, target
	}
	return page, true, &instance.Request{Page: page}
}

// explicitDocumentPath is the document named on the command line: a remote
// URI or scp-style host:path, which is fetched once the window is up, or a
// local file, which must exist.
func explicitDocumentPath(path string) (string, error) {
	if uri, ok, err := remote.FromArg(path); ok {
		return uri, err
	}
	path = config.AbsoluteDocumentPath(path)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("open document: %w", err)
	}
	return path, nil
}

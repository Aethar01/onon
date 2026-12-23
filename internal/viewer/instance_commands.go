package viewer

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"

	"onon/internal/instance"
	"onon/internal/remote"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// raiseWindow brings this window forward, so handing a document to a running
// instance surfaces it rather than silently changing a hidden window.
func (a *App) raiseWindow() {
	if a.window == nil {
		return
	}
	sdl.RaiseWindow(a.window)
}

// EnableSingleInstance makes this window reachable by other onon processes
// that open the same document. The address follows the open document, so
// switching files hands the old address back and claims the new one.
func (a *App) EnableSingleInstance() {
	a.singleInstance = true
	for _, t := range a.tabList() {
		t.rebindInstanceServer(true, a.wakeLoop, a.logf)
	}
	g := a.windowGroup()
	if g.server != nil {
		return // the process listens already
	}
	address, err := instance.WindowAddressFor(os.Getpid())
	if err == nil {
		g.server, err = instance.Listen(address)
	}
	if err != nil {
		a.logf("not listening for new tabs: %v", err)
		return
	}
	g.server.SetOnDelivery(func() { g.waker.wake() })
	a.noteLastWindow()
}

// noteLastWindow records this window as the one focused last, which
// --tab opens documents in.
func (a *App) noteLastWindow() {
	server := a.windowGroup().server
	if server == nil {
		return
	}
	last := instance.LastWindow{Address: server.Address(), Args: a.launchArgs}
	if err := instance.NoteLastWindow(last); err != nil {
		a.logf("cannot record the last window: %v", err)
	}
}

// rebindInstanceServer points the active tab's listener at its current document.
func (a *App) rebindInstanceServer() {
	a.tab.rebindInstanceServer(a.singleInstance, a.wakeLoop, a.logf)
}

// rebindInstanceServer points t's listener at t's current document. Losing the
// address is normal when another window already shows this file; that window
// answers for it and this one simply does not listen.
func (t *tab) rebindInstanceServer(singleInstance bool, wake func(), logf func(string, ...any)) {
	if !singleInstance || t == nil {
		return
	}
	// Work out what this document needs before touching the current listener,
	// so an unchanged document keeps the address it already holds.
	wanted := ""
	if path := cmp.Or(t.docPath, t.pendingPath); path != "" {
		address, err := instance.AddressFor(path)
		if err != nil {
			logf("single instance unavailable: %v", err)
		} else {
			wanted = address
		}
	}
	if t.instanceServer != nil && t.instanceAddress == wanted {
		return
	}
	if t.instanceServer != nil {
		t.instanceServer.Close()
		t.instanceServer = nil
		t.instanceAddress = ""
	}
	if wanted == "" {
		return
	}
	address := wanted
	server, err := instance.Listen(address)
	if err != nil {
		logf("not listening for %q: %v", remote.Display(t.docPath), err)
		return
	}
	server.SetOnDelivery(wake)
	t.instanceServer = server
	t.instanceAddress = address
	logf("listening for instance commands on %q", address)
}

// CloseInstanceServer releases every tab's address at shutdown.
func (a *App) CloseInstanceServer() {
	g := a.windowGroup()
	g.server.Close()
	g.server = nil
	for _, t := range a.tabList() {
		if t.instanceServer != nil {
			t.instanceServer.Close()
			t.instanceServer = nil
			t.instanceAddress = ""
		}
	}
}

// pollInstanceCommands applies anything another process asked for. Each
// tab listens for its own document, so a request shows the tab it reached
// before it is applied. It runs on the main thread from the event loop,
// which is what makes it safe to touch viewer state directly. It reports
// whether anything changed.
func (a *App) pollInstanceCommands() bool {
	// The process's own address asks the focused window.
	changed := a == a.windowGroup().focused && a.pollWindowCommands()
	// Applying one may change the tabs, so it goes by a copy of them.
	a.polledTabs = append(a.polledTabs[:0], a.tabList()...)
	defer func() { clear(a.polledTabs) }()
	for _, t := range a.polledTabs {
		for t.instanceServer != nil {
			var delivery instance.Delivery
			select {
			case delivery = <-t.instanceServer.Deliveries():
			default:
			}
			if delivery.Request.Command == "" {
				break
			}
			if i := slices.Index(a.tabList(), t); i >= 0 {
				a.selectTab(i)
			}
			a.loadPendingTab() // a restored tab in a window of its own
			err := a.applyInstanceRequest(delivery.Request)
			if err == nil {
				a.windowGroup().focused.openAlongside(delivery.Request.More)
			}
			delivery.Reply(err)
			if err != nil {
				a.logf("instance command %q failed: %v", delivery.Request.Command, err)
			} else {
				a.logf("instance command %q applied path=%q page=%d", delivery.Request.Command,
					remote.Display(delivery.Request.Path), delivery.Request.Page)
			}
			changed = true
		}
	}
	return changed
}

// pollWindowCommands applies what other processes asked of the window
// rather than of a document: opening one in a new tab, and running a
// command in the tab that shows it.
func (a *App) pollWindowCommands() bool {
	server := a.windowGroup().server
	if server == nil {
		return false
	}
	changed := false
	for {
		select {
		case delivery := <-server.Deliveries():
			var err error
			switch request := delivery.Request; request.Command {
			case "open-tab":
				err = a.applyInstanceOpenTab(request)
			case "open-document":
				err = a.applyInstanceOpenDocument(request)
			case "run":
				err = a.applyInstanceRun(request.Text)
			default:
				err = fmt.Errorf("unknown command %q", request.Command)
			}
			if err == nil {
				a.windowGroup().focused.openAlongside(delivery.Request.More)
			}
			delivery.Reply(err)
			if err != nil {
				a.logf("window command %q failed: %v", delivery.Request.Command, err)
			}
			changed = true
		default:
			return changed
		}
	}
}

// applyInstanceOpenTab opens a document in a new tab, or shows the tab it
// is open in, at the page asked for.
func (a *App) applyInstanceOpenTab(request instance.Request) error {
	if request.Path == "" {
		a.newEmptyTab()
	} else {
		// A new tab even when one shows the document: --unique, with
		// --tab, has found any such tab before asking.
		path, page, err := a.resolveDocumentArg(request.Path)
		if err != nil {
			return err
		}
		if a.tabsOff() && !a.tabIsEmpty() {
			// A new window, which goes to the page as it opens.
			return a.openNewTab(path, cmp.Or(request.Page, page))
		}
		if err := a.openNewTab(path, page); err != nil {
			return err
		}
	}
	// With native tabs the tab is a window of its own, now the focused one.
	w := a.windowGroup().focused
	w.raiseWindow()
	if request.Page <= 0 {
		w.pendingRedraw = true
		return nil
	}
	jump := instanceJump{page: request.Page, x: request.X, y: request.Y, hasPoint: request.HasPoint}
	if w.pageCount == 0 {
		w.pendingInstanceJump = &jump
		return nil
	}
	return w.applyInstanceJump(jump)
}

// applyInstanceOpenDocument opens a document as one the system sends is,
// where open_documents says, and goes to the page asked for there.
func (a *App) applyInstanceOpenDocument(request instance.Request) error {
	a.handleDroppedFile(request.Path, 0)
	w := a.windowGroup().focused
	w.raiseWindow()
	if request.Page <= 0 {
		w.pendingRedraw = true
		return nil
	}
	jump := instanceJump{page: request.Page, x: request.X, y: request.Y, hasPoint: request.HasPoint}
	if w.pageCount == 0 {
		w.pendingInstanceJump = &jump
		return nil
	}
	return w.applyInstanceJump(jump)
}

func (a *App) applyInstanceRequest(request instance.Request) error {
	switch request.Command {
	case "open":
		return a.applyInstanceOpen(request)
	case "run":
		return a.applyInstanceRun(request.Text)
	default:
		return fmt.Errorf("unknown command %q", request.Command)
	}
}

const unknownCommandPrefix = "unknown command: "

func (a *App) applyInstanceRun(command string) error {
	if command == "" {
		return fmt.Errorf("run: empty command")
	}
	// Clear first: the window keeps the last message indefinitely, so without
	// this a stale failure would be blamed on the command that follows it.
	previous := a.message
	a.message = ""
	// Built-in and plugin commands share this entry point, so an outside tool
	// can drive anything the command line can.
	if err := a.RunCommand(command); err != nil {
		return err
	}
	if strings.HasPrefix(a.message, unknownCommandPrefix) {
		return fmt.Errorf("%s", a.message)
	}
	if a.message == "" {
		// The command said nothing, so leave the window as it was.
		a.message = previous
	}
	return nil
}

func (a *App) applyInstanceOpen(request instance.Request) error {
	if request.Path != "" && request.Path != a.docPath {
		if err := a.Open(request.Path); err != nil {
			return err
		}
	}
	a.raiseWindow()
	if request.Page <= 0 {
		a.pendingRedraw = true
		return nil
	}
	// A document that is still loading has no page count yet, so the jump is
	// deferred until metrics arrive rather than being rejected.
	if a.pageCount == 0 {
		a.pendingInstanceJump = &instanceJump{page: request.Page, x: request.X, y: request.Y, hasPoint: request.HasPoint}
		return nil
	}
	return a.applyInstanceJump(instanceJump{page: request.Page, x: request.X, y: request.Y, hasPoint: request.HasPoint})
}

type instanceJump struct {
	page     int
	x, y     float64
	hasPoint bool
}

func (a *App) applyInstanceJump(jump instanceJump) error {
	if jump.hasPoint {
		// Command-line coordinates are measured from the page's top-left corner,
		// which is what an outside tool can know. The viewer works in the page's
		// own space, so shift by the box origin. This also matches synctex's
		// convention, so its output can be passed through unchanged.
		x, y := a.pageRelativeToDocument(jump.page, jump.x, jump.y)
		return a.GotoDocumentPoint(jump.page, x, y)
	}
	if jump.page < 1 || jump.page > a.pageCount {
		return fmt.Errorf("page %d out of range [1,%d]", jump.page, a.pageCount)
	}
	if err := a.GotoPage(jump.page); err != nil {
		return err
	}
	a.pendingRedraw = true
	return nil
}

// flushPendingInstanceJump applies a jump that arrived before the document was
// ready. It is called once page metrics exist.
func (a *App) flushPendingInstanceJump() {
	if a.pendingInstanceJump == nil || a.pageCount == 0 {
		return
	}
	jump := *a.pendingInstanceJump
	a.pendingInstanceJump = nil
	if err := a.applyInstanceJump(jump); err != nil {
		a.logf("deferred instance jump: %v", err)
	}
}

// pageRelativeToDocument converts a point measured from a page's top-left
// corner into the page's own coordinate space.
func (a *App) pageRelativeToDocument(page int, x, y float64) (float64, float64) {
	index := page - 1
	if index < 0 || index >= len(a.pageMetrics) {
		return x, y
	}
	bounds := a.pageMetrics[index].bounds
	return x + float64(bounds.X0), y + float64(bounds.Y0)
}

// QueueStartupCommand defers a --command until plugins have loaded, so asking
// a viewer that is not running yet to do something still works.
func (a *App) QueueStartupCommand(command string) {
	if command != "" {
		a.pendingInstanceCommand = command
	}
}

// flushPendingInstanceCommand runs a queued startup command. It is called once
// the document and plugins are ready.
func (a *App) flushPendingInstanceCommand() {
	if a.pendingInstanceCommand == "" {
		return
	}
	command := a.pendingInstanceCommand
	a.pendingInstanceCommand = ""
	if err := a.RunCommand(command); err != nil {
		a.logf("startup command %q: %v", command, err)
	}
}

// QueueStartupJump defers a --goto until the document has loaded. The viewer
// starts before page metrics exist, so the jump cannot be applied immediately.
func (a *App) QueueStartupJump(page int, x, y float64, hasPoint bool) {
	if page <= 0 {
		return
	}
	a.pendingInstanceJump = &instanceJump{page: page, x: x, y: y, hasPoint: hasPoint}
}

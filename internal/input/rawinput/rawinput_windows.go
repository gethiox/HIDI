package rawinput

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	hid    = windows.NewLazySystemDLL("hid.dll")

	procRegisterClassEx         = user32.NewProc("RegisterClassExW")
	procCreateWindowEx          = user32.NewProc("CreateWindowExW")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procDefWindowProc           = user32.NewProc("DefWindowProcW")
	procGetMessage              = user32.NewProc("GetMessageW")
	procDispatchMessage         = user32.NewProc("DispatchMessageW")
	procPostMessage             = user32.NewProc("PostMessageW")
	procPostQuitMessage         = user32.NewProc("PostQuitMessage")
	procRegisterRawInputDevices = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = user32.NewProc("GetRawInputData")
	procGetRawInputDeviceList   = user32.NewProc("GetRawInputDeviceList")
	procGetRawInputDeviceInfo   = user32.NewProc("GetRawInputDeviceInfoW")
	procSetWindowsHookEx        = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx     = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx          = user32.NewProc("CallNextHookEx")
	procSendInput               = user32.NewProc("SendInput")
	procPostThreadMessage       = user32.NewProc("PostThreadMessageW")
	procSetTimer                = user32.NewProc("SetTimer")
	procGetProductString        = hid.NewProc("HidD_GetProductString")
	procHidGetAttributes        = hid.NewProc("HidD_GetAttributes")
	cfgmgr                      = windows.NewLazySystemDLL("cfgmgr32.dll")
	procLocateDevNode           = cfgmgr.NewProc("CM_Locate_DevNodeW")
	procGetDevNodeProperty      = cfgmgr.NewProc("CM_Get_DevNode_PropertyW")
	procHidGetCaps              = hid.NewProc("HidP_GetCaps")
	procHidGetValueCaps         = hid.NewProc("HidP_GetValueCaps")
	procHidGetButtonCaps        = hid.NewProc("HidP_GetButtonCaps")
	procHidGetUsages            = hid.NewProc("HidP_GetUsages")
	procHidGetData              = hid.NewProc("HidP_GetData")
	procHidMaxDataListLength    = hid.NewProc("HidP_MaxDataListLength")
	procHidGetUsageValueArray   = hid.NewProc("HidP_GetUsageValueArray")
	procHidSetFeature           = hid.NewProc("HidD_SetFeature")
	procHidGetPreparsedData     = hid.NewProc("HidD_GetPreparsedData")
	procHidFreePreparsedData    = hid.NewProc("HidD_FreePreparsedData")
)

// Constants from winuser.h.
const (
	wmDestroy           = 0x0002
	wmClose             = 0x0010
	wmQuit              = 0x0012
	wmTimer             = 0x0113
	wmInput             = 0x00FF
	wmInputDeviceChange = 0x00FE
	wmKeyUp             = 0x0101
	wmSysKeyUp          = 0x0105

	deviceArrival = 1
	deviceRemoval = 2

	ridInput          = 0x10000003
	ridiDeviceName    = 0x20000007
	ridiDeviceInfo    = 0x2000000b
	ridiPreparsedData = 0x20000005
	ridevInputSink    = 0x00000100 // receive input without being the active window
	ridevDevNotify    = 0x00002000 // be told when devices come and go
	usagePageDesktop  = 0x01
	usageKeyboard     = 0x06
	whKeyboardLL      = 13
	llkhfInjected     = 0x10
	hwndMessage       = ^uintptr(2) // HWND_MESSAGE: a window that only receives messages
	notFoundDeviceMsg = "the device was unplugged"

	// From hidpi.h: the kind of report that carries input, and the answer
	// of a function that worked.
	hidpInput         = 0
	hidpStatusSuccess = 0x00110000
)

// Structures from winuser.h, as laid out on 64-bit Windows.
type (
	wndClassEx struct {
		size       uint32
		style      uint32
		wndProc    uintptr
		clsExtra   int32
		wndExtra   int32
		instance   windows.Handle
		icon       windows.Handle
		cursor     windows.Handle
		background windows.Handle
		menuName   *uint16
		className  *uint16
		iconSm     windows.Handle
	}
	message struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		pt      [2]int32
		private uint32
	}
	rawInputDevice struct {
		usagePage uint16
		usage     uint16
		flags     uint32
		target    uintptr
	}
	rawInputHeader struct {
		typ    uint32
		size   uint32
		device uintptr
		wParam uintptr
	}
	rawKeyboard struct {
		makeCode         uint16
		flags            uint16
		reserved         uint16
		vKey             uint16
		message          uint32
		extraInformation uint32
	}
	rawInputDeviceList struct {
		device uintptr
		typ    uint32
	}
	// ridDeviceInfo is RID_DEVICE_INFO with the fields of its HID variant.
	ridDeviceInfo struct {
		size      uint32
		typ       uint32
		vendor    uint32
		product   uint32
		version   uint32
		usagePage uint16
		usage     uint16
		_         [8]byte
	}
	// hidpCaps is HIDP_CAPS, which is made of 16-bit numbers only.
	hidpCaps struct {
		usage, usagePage                                           uint16
		inputReportLength, outputReportLength, featureReportLength uint16
		_                                                          [17]uint16
		linkNodes                                                  uint16
		inputButtonCaps                                            uint16
		inputValueCaps                                             uint16
		_                                                          [7]uint16
	}
	// hidpButtonCaps is HIDP_BUTTON_CAPS.
	hidpButtonCaps struct {
		usagePage      uint16
		reportID       uint8
		isAlias        uint8
		bitField       uint16
		linkCollection uint16
		linkUsage      uint16
		linkUsagePage  uint16
		isRange        uint8
		isStringRange  uint8
		isDesignRange  uint8
		isAbsolute     uint8
		reportCount    uint16
		_              uint16
		_              [9]uint32
		usageMin       uint16
		usageMax       uint16
		_              [6]uint16
	}
	// hidpValueCaps is HIDP_VALUE_CAPS.
	hidpValueCaps struct {
		usagePage      uint16
		reportID       uint8
		isAlias        uint8
		bitField       uint16
		linkCollection uint16
		linkUsage      uint16
		linkUsagePage  uint16
		isRange        uint8
		isStringRange  uint8
		isDesignRange  uint8
		isAbsolute     uint8
		hasNull        uint8
		_              uint8
		bitSize        uint16
		reportCount    uint16
		_              [5]uint16
		unitsExp       uint32
		units          uint32
		logicalMin     int32
		logicalMax     int32
		physicalMin    int32
		physicalMax    int32
		usageMin       uint16 // the usage itself when isRange is 0
		usageMax       uint16
		_              [4]uint16
		dataIndexMin   uint16 // the index itself when isRange is 0
		dataIndexMax   uint16
	}
	// hidpData is HIDP_DATA: one control of a report, named by the index
	// Windows gave it, and its value.
	hidpData struct {
		index uint16
		_     uint16
		value uint32
	}
	kbdLLHook struct {
		vkCode    uint32
		scanCode  uint32
		flags     uint32
		time      uint32
		extraInfo uintptr
	}
)

// ErrClosed and ErrDisconnected are what [Device.Err] returns.
var (
	ErrClosed       = errors.New("the device was closed")
	ErrDisconnected = errors.New(notFoundDeviceMsg)
)

// Watcher finds the keyboards and game controllers of the system, those
// present when it starts and those plugged in afterwards, and reads them.
type Watcher struct {
	opts    Options
	devices chan *Device
	hwnd    uintptr
	done    chan struct{}
	close   sync.Once

	// The fields below belong to the window's thread.
	byHandle map[uintptr]*Device // one entry for each interface
	byGroup  map[string]*Device
	// followers read the interfaces that are read from their devices,
	// those of game controllers and of media keys, each on a goroutine
	// of its own; see follow.
	followers map[uintptr]*follower
	// orphans are interfaces of media keys whose keyboard is not known
	// yet, with the group of their device.
	orphans map[uintptr]string
	hook    uintptr
	buf     []byte // what Windows reports is read into this

	// rejected holds the interfaces that were looked at and are of no
	// use, so that their input is not looked into again and again.
	rejected map[uintptr]bool

	// gate decides what the hook swallows. Its maps belong to the hook's
	// thread.
	gate gate
	// The hook runs on a thread of its own: Windows waits for the hook
	// before any program gets a key, and removes a hook that is slow to
	// answer, without a word. The window's thread asks devices for their
	// names, which can take seconds for one that is asleep.
	hookThread uint32
	hookDone   chan struct{}

	// keys guards what both threads use: claims, which decides which
	// keyboard gets a swallowed key, and the down map of every keyboard.
	keys   sync.Mutex
	claims claims[*Device]
}

// the watcher whose hook and window procedure run; Windows calls them
// without an argument to tell watchers apart, and there is only ever one.
var current atomic.Pointer[Watcher]

// Options change what a [Watcher] takes in.
type Options struct {
	// SkipXInput leaves alone the controllers Windows also offers through
	// XInput, for a caller that reads them there.
	SkipXInput bool
	// Problem, if set, is told of a device that cannot be used as it
	// should. It is called from several goroutines.
	Problem func(what string, err error)
}

// reportReader turns the reports of one interface into events.
type reportReader interface {
	read(report []byte, at time.Time) []control.Event
}

// Watch starts watching for keyboards and game controllers.
func Watch(opts Options) (*Watcher, error) {
	w := &Watcher{
		opts:      opts,
		devices:   make(chan *Device, 16),
		done:      make(chan struct{}),
		byHandle:  map[uintptr]*Device{},
		byGroup:   map[string]*Device{},
		followers: map[uintptr]*follower{},
		orphans:   map[uintptr]string{},
		rejected:  map[uintptr]bool{},
		hookDone:  make(chan struct{}),
	}
	w.gate.owner = w.nextOwner
	if !current.CompareAndSwap(nil, w) {
		return nil, errors.New("input devices are already being watched")
	}
	ready := make(chan error, 1)
	go w.run(ready)
	if err := <-ready; err != nil {
		current.Store(nil)
		return nil, err
	}
	return w, nil
}

// Devices returns the channel new devices arrive on. Whoever receives a
// device owns it and must close it. The channel is closed when the watcher
// is closed.
func (w *Watcher) Devices() <-chan *Device { return w.devices }

// Close stops the watcher and ends every device it delivered.
func (w *Watcher) Close() error {
	w.close.Do(func() {
		procPostMessage.Call(w.hwnd, wmClose, 0, 0)
		// The window's thread ends on that message. Should it not, HIDI
		// still has to be able to stop.
		select {
		case <-w.done:
		case <-time.After(3 * time.Second):
		}
	})
	return nil
}

// run is the window's thread: it creates the window, asks for raw input,
// installs the hook and then handles messages until the window is closed.
// Windows delivers all three kinds of call on the thread that set them up.
func (w *Watcher) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)
	defer current.Store(nil)

	fail := func(what string, err error) {
		ready <- fmt.Errorf("%s: %w", what, err)
	}
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		fail("finding the program's module", err)
		return
	}
	className, _ := windows.UTF16PtrFromString("HIDI input")
	class := wndClassEx{wndProc: windows.NewCallback(windowProc), instance: instance, className: className}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); r == 0 && !errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		fail("registering the window class", err)
		return
	}
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, uintptr(instance), 0)
	if hwnd == 0 {
		fail("creating the message window", err)
		return
	}
	w.hwnd = hwnd

	// Raw Input is asked for keyboards only. Game controllers are read
	// from their devices directly, see follow: what Windows delivers
	// through Raw Input it also takes for somebody using the machine,
	// and a stick that never quite rests, which reports all the time,
	// then keeps the screen from ever turning off, whether HIDI is on or
	// not. A key that is pressed is somebody using the machine.
	requests := []rawInputDevice{{usagePage: usagePageDesktop, usage: usageKeyboard, flags: ridevInputSink | ridevDevNotify, target: hwnd}}
	if r, _, err := procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&requests[0])), uintptr(len(requests)), unsafe.Sizeof(requests[0])); r == 0 {
		procDestroyWindow.Call(hwnd)
		fail("registering for keyboard input", err)
		return
	}
	// Windows announces keyboards that come and go. Game controllers
	// are looked for every second, in the list Windows keeps of all
	// input devices.
	procSetTimer.Call(hwnd, scanTimer, 1000, 0)
	hooked := make(chan error, 1)
	go w.runHook(instance, hooked)
	if err := <-hooked; err != nil {
		procDestroyWindow.Call(hwnd)
		fail("installing the keyboard hook", err)
		return
	}
	defer func() {
		procPostThreadMessage.Call(uintptr(w.hookThread), wmQuit, 0, 0)
		select {
		case <-w.hookDone:
		case <-time.After(time.Second):
		}
	}()

	// Asking for notifications makes Windows announce the devices that
	// are there already; listing them as well covers a Windows that does
	// not, and add ignores what it has seen.
	handles, _ := deviceHandles()
	for _, handle := range handles {
		w.add(handle)
	}
	ready <- nil

	var msg message
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break // WM_QUIT, or the window is gone
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	for handle := range w.followers {
		w.unfollow(handle)
	}
	for _, d := range w.byGroup {
		d.end(ErrClosed)
	}
	close(w.devices)
}

// runHook is the hook's thread: it installs the hook and handles messages,
// which is how Windows calls the hook, until it is told to quit.
func (w *Watcher) runHook(instance windows.Handle, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.hookDone)

	hook, _, err := procSetWindowsHookEx.Call(whKeyboardLL, windows.NewCallback(keyboardHook), uintptr(instance), 0)
	if hook == 0 {
		ready <- err
		return
	}
	defer procUnhookWindowsHookEx.Call(hook)
	w.hook, w.hookThread = hook, windows.GetCurrentThreadId()
	ready <- nil

	var msg message
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return // WM_QUIT
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// Virtual key codes of the keys the hook names differently from Raw Input.
const (
	vkPause    = 0x13
	vkNumLock  = 0x90
	vkRShift   = 0xA1
	keyRShift  = 54
	keyNumLock = 69
	keyPause   = 119
)

// hookKeyCode is keyCode for what the hook is told. For three keys the
// hook's scan code and prefix differ from what Raw Input reports: right
// Shift and Num Lock come with the prefix, and Pause as Num Lock's code
// without it. Those are told by their virtual key code.
func hookKeyCode(vk uint32, scan, flags uint16) (uint16, bool) {
	switch vk {
	case vkRShift:
		return keyRShift, true
	case vkNumLock:
		return keyNumLock, true
	case vkPause:
		return keyPause, true
	}
	if code, ok := keyCode(scan, flags); ok {
		return code, true
	}
	// A key Windows made of a consumer control may come without a scan
	// code.
	code, ok := mediaKeys[vk]
	return code, ok
}

// windowProc receives the window's messages.
func windowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	w := current.Load()
	if w != nil {
		switch uint32(msg) {
		case wmInput:
			w.input(lParam)
		case wmTimer:
			if wParam == scanTimer {
				w.scan()
				return 0
			}
		case wmInputDeviceChange:
			switch wParam {
			case deviceArrival:
				w.add(lParam)
			case deviceRemoval:
				w.remove(lParam)
			}
			return 0
		case wmClose:
			procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// keyboardHook sees every key before other programs do, without knowing
// its keyboard. Returning 1 swallows the key.
func keyboardHook(code int32, wParam, lParam uintptr) uintptr {
	w := current.Load()
	if code >= 0 && w != nil {
		// lParam is the address of a structure owned by Windows.
		info := *(*kbdLLHook)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
		// What programs type is let through, with one exception: the
		// media keys Windows itself makes of a keyboard's consumer
		// controls, should it mark them as typed. They are the
		// keyboard's keys.
		_, media := mediaKeys[info.vkCode]
		if info.flags&llkhfInjected == 0 || media && info.scanCode == 0 {
			// The hook names the key by its scan code too, which gives
			// the code HIDI knows it by.
			var flags uint16
			if info.flags&llkhfExtended != 0 {
				flags = flagE0
			}
			code, known := hookKeyCode(info.vkCode, uint16(info.scanCode), flags)
			// Two keys can share a virtual key code, Enter and the Enter
			// of the keypad for one, so the gate tells keys apart by
			// their scan code where there is one.
			id := info.scanCode | uint32(flags)<<16
			if info.scanCode == 0 {
				id = info.vkCode | 1<<31
			}
			up := wParam == wmKeyUp || wParam == wmSysKeyUp
			if w.gate.swallowKey(id, code, known, up) {
				// Raw Input will not report this key: Windows drops it
				// there too. So it is taken from here.
				// A media key is not taken from here: its interface
				// is read, see follow, and says which keyboard it is
				// on.
				if known && !media {
					w.swallowed(code, !up)
				}
				return 1
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return r
}

// deviceHandles lists the interfaces of keyboards and of other HID devices
// that are present; add tells the game controllers among the latter. ok is
// false when Windows gave no list, which is not the same as an empty one.
func deviceHandles() (handles []uintptr, ok bool) {
	return listHandles(func(typ uint32) bool { return typ == rimTypeKeyboard || typ == rimTypeHID })
}

// listHandles lists the interfaces of the types that are wanted.
func listHandles(wanted func(typ uint32) bool) (handles []uintptr, ok bool) {
	size := unsafe.Sizeof(rawInputDeviceList{})
	// A device that arrives between the question for the number and the
	// one for the list makes the list too short for Windows, which then
	// fails. The question is asked again.
	for range 3 {
		var count uint32
		if r, _, _ := procGetRawInputDeviceList.Call(0, uintptr(unsafe.Pointer(&count)), size); int32(r) < 0 {
			return nil, false
		}
		if count == 0 {
			return nil, true
		}
		list := make([]rawInputDeviceList, count)
		n, _, _ := procGetRawInputDeviceList.Call(uintptr(unsafe.Pointer(&list[0])), uintptr(unsafe.Pointer(&count)), size)
		if int32(n) < 0 {
			continue
		}
		for _, entry := range list[:min(int(n), len(list))] {
			if wanted(entry.typ) {
				handles = append(handles, entry.device)
			}
		}
		return handles, true
	}
	return nil, false
}

// devicePath returns the interface path of a raw input device.
func devicePath(handle uintptr) string {
	var n uint32
	procGetRawInputDeviceInfo.Call(handle, ridiDeviceName, 0, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	r, _, _ := procGetRawInputDeviceInfo.Call(handle, ridiDeviceName, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if int32(r) <= 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// openToAsk opens a device to ask what it says about itself. Windows opens
// keyboards for itself alone, but answers such questions for a handle that
// was opened without asking to read or write.
func openToAsk(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// hidAttributes is HIDD_ATTRIBUTES.
type hidAttributes struct {
	size                     uint32
	vendor, product, version uint16
}

// identify tells what an interface belongs to: its maker and product, and the
// piece of hardware.
func identify(info ridDeviceInfo, path string) identity {
	id := parsePath(path)
	if id.vendor == 0 {
		if info.typ == rimTypeHID && !isConsumerControl(info.usagePage, info.usage) {
			id.vendor, id.product = uint16(info.vendor), uint16(info.product)
		} else {
			id.vendor, id.product = productID(path)
		}
	}
	// The interfaces of one piece of hardware share its container; where
	// Windows names none, what the path says has to do.
	if c := Container(path); c != "" {
		id.group = c
	}
	return id
}

// productID asks the device for its vendor and product, for one whose path
// does not say them. Both are 0 where it does not answer.
func productID(path string) (vendor, product uint16) {
	h, err := openToAsk(path)
	if err != nil {
		return 0, 0
	}
	defer windows.CloseHandle(h)
	var a hidAttributes
	a.size = uint32(unsafe.Sizeof(a))
	if r, _, _ := procHidGetAttributes.Call(uintptr(h), uintptr(unsafe.Pointer(&a))); r&0xff == 0 {
		return 0, 0
	}
	return a.vendor, a.product
}

// productName asks the device for the name it gives itself.
func productName(path string) string {
	h, err := openToAsk(path)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [127]uint16
	// The answer is one byte; the rest of the register is not defined.
	if r, _, _ := procGetProductString.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), unsafe.Sizeof(buf)); r&0xff == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// deviceInfo asks Windows what kind of device an interface is.
func deviceInfo(handle uintptr) (ridDeviceInfo, bool) {
	var info ridDeviceInfo
	info.size = uint32(unsafe.Sizeof(info))
	n := info.size
	r, _, _ := procGetRawInputDeviceInfo.Call(handle, ridiDeviceInfo, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n)))
	return info, int32(r) > 0
}

// devPropKey is DEVPROPKEY: a property of a device in Windows' tree of
// devices.
type devPropKey struct {
	fmtid windows.GUID
	pid   uint32
}

// containerIDKey is DEVPKEY_Device_ContainerId: the identifier that every
// function of one piece of hardware shares. A keyboard that presents its
// keys, its media keys and a few more interfaces is several devices to
// Windows, each with an instance of its own, and one container.
var containerIDKey = devPropKey{
	fmtid: windows.GUID{Data1: 0x8c7ed206, Data2: 0x3f8a, Data3: 0x4827, Data4: [8]byte{0xb3, 0xab, 0xae, 0x9e, 0x1f, 0xae, 0xfc, 0x6c}},
	pid:   2,
}

// noContainer is what Windows reports for hardware that is part of the
// machine and has no container of its own.
var noContainer = windows.GUID{Data4: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}

// Container returns the identifier of the piece of hardware an interface
// belongs to, by the path of the interface, or an empty string where
// Windows does not tell. A keyboard has it as its location.
func Container(path string) string {
	id := instanceID(path)
	if id == "" {
		return ""
	}
	name, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return ""
	}
	var node uint32
	if r, _, _ := procLocateDevNode.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(name)), 0); r != 0 {
		return ""
	}
	var (
		kind  uint32
		guid  windows.GUID
		size  = uint32(unsafe.Sizeof(guid))
		empty windows.GUID
	)
	r, _, _ := procGetDevNodeProperty.Call(uintptr(node), uintptr(unsafe.Pointer(&containerIDKey)),
		uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&size)), 0)
	if r != 0 || guid == empty || guid == noContainer {
		return ""
	}
	return guid.String()
}

// add takes in an interface of a keyboard or a game controller. The
// interfaces of one piece of hardware become one device, which is
// delivered when its first interface appears.
func (w *Watcher) add(handle uintptr) {
	if handle == 0 || w.byHandle[handle] != nil || w.rejected[handle] {
		return
	}
	// The media keys of a device are of use once its keyboard is known.
	if group, waiting := w.orphans[handle]; waiting {
		if d := w.byGroup[group]; d == nil || d.controller {
			return
		}
		delete(w.orphans, handle)
	}
	switch w.take(handle) {
	case useless:
		w.rejected[handle] = true
	case taken, later:
	}
}

// verdict is what came of looking at an interface.
type verdict int

const (
	useless verdict = iota // of no use to HIDI
	taken                  // in use
	later                  // of use once another interface of its device is
)

// scanTimer names the timer that has the list of devices looked through.
const scanTimer = 1

// scan takes in the devices that have appeared and lets go of those that
// are gone, by the list Windows keeps of all input devices.
func (w *Watcher) scan() {
	handles, ok := deviceHandles()
	if !ok {
		// Without the list, every device would look gone. The next look
		// is a second away.
		return
	}
	there := map[uintptr]bool{}
	for _, handle := range handles {
		there[handle] = true
		w.add(handle)
	}
	for handle := range w.rejected {
		if !there[handle] {
			delete(w.rejected, handle) // the number may be given out again
		}
	}
	for handle := range w.orphans {
		if !there[handle] {
			delete(w.orphans, handle)
		}
	}
	for handle := range w.followers {
		if !there[handle] {
			w.remove(handle)
		}
	}
}

// follower reads one interface from its device.
type follower struct {
	// stop, when set, ends the reading.
	stop windows.Handle
}

// readAgain is how long follow waits before it reads an interface again
// after a read failed: the watcher ends the reading before that where the
// device is gone.
const readAgain = 2 * time.Second

// follow reads the reports of one interface, of a game controller or of
// a keyboard's media keys, from the device itself, until the device is
// gone or stop is set, and hands each to deliver. It runs on a goroutine
// of its own. The reports are the same that Raw Input would deliver, the
// number of the report first.
//
// Where a read fails, the device is usually gone, and the next look
// through the list of devices, asked for at once, sets stop. Where it is
// still there, as it may be after the system slept, it is opened and read
// again.
func (w *Watcher) follow(path string, deliver func(report []byte), stop windows.Handle, name string) {
	defer windows.CloseHandle(stop)
	for again := false; ; again = true {
		began, err := readReports(path, deliver, stop)
		if err == nil {
			return // told to stop
		}
		if !began && !again {
			// It cannot be read at all.
			if w.opts.Problem != nil {
				w.opts.Problem(name, fmt.Errorf("failed to read input: %w", err))
			}
			return
		}
		procPostMessage.Call(w.hwnd, wmTimer, scanTimer, 0)
		if which, err := windows.WaitForSingleObject(stop, uint32(readAgain/time.Millisecond)); err != nil || which != uint32(windows.WAIT_TIMEOUT) {
			return
		}
	}
}

// readReports opens an interface and hands each report to deliver until
// stop is set, when it returns no error, or a read fails. began says
// whether it came to reading.
func readReports(path string, deliver func(report []byte), stop windows.Handle) (began bool, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	// A report has the length the device declares.
	length := 0
	if caps, ok := openCaps(h); ok {
		length = int(caps.inputReportLength)
	}
	if length <= 0 {
		return false, errors.New("device does not report its report size")
	}
	arrived, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(arrived)
	// What Windows writes into while a read is under way must stay where
	// it is: both are on the heap, not on a stack that may be moved.
	state := &struct {
		overlapped windows.Overlapped
		buf        []byte
	}{buf: make([]byte, length)}
	defer runtime.KeepAlive(state)
	for {
		state.overlapped = windows.Overlapped{HEvent: arrived}
		var n uint32
		err := windows.ReadFile(h, state.buf, &n, &state.overlapped)
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			which, werr := windows.WaitForMultipleObjects([]windows.Handle{arrived, stop}, false, windows.INFINITE)
			if werr != nil || which != windows.WAIT_OBJECT_0 {
				// Told to stop: the read is called off, and waited
				// for, since Windows may still write into the buffer.
				windows.CancelIoEx(h, &state.overlapped)
				windows.GetOverlappedResult(h, &state.overlapped, &n, true)
				return true, nil
			}
			err = windows.GetOverlappedResult(h, &state.overlapped, &n, false)
		}
		if err != nil {
			return true, err
		}
		if n == 0 {
			continue
		}
		deliver(state.buf[:n])
	}
}

// take is add for an interface that was not looked at yet.
func (w *Watcher) take(handle uintptr) verdict {
	info, ok := deviceInfo(handle)
	if !ok {
		return useless
	}
	what := kindOf(info.typ, info.usagePage, info.usage, info.vendor, info.product)
	if what == kindOther || what == kindMouse {
		return useless
	}
	steam, media := what == kindSteam, what == kindMedia
	controller := steam || what == kindController
	path := devicePath(handle)
	if path == "" {
		return useless
	}
	id := identify(info, path)
	if !controller && isSteamController(id.vendor, id.product) {
		// The keyboard a Steam Controller pretends to be while nobody
		// reads it. HIDI reads the controller itself.
		return useless
	}
	kind, typ, group := "Keyboard", control.DeviceKeyboard, id.group
	// deliver takes the reports of an interface that is read from the
	// device; see follow. It is given the device they belong to.
	var deliver func(d *Device) func(report []byte)
	var has []control.Input // what a game controller's interface declares
	events := func(reader reportReader) {
		deliver = func(d *Device) func([]byte) {
			return func(report []byte) {
				for _, ev := range reader.read(report, time.Now()) {
					d.queue.put(ev)
				}
			}
		}
	}
	if media {
		// The media keys of a keyboard, which belong to the device its
		// keys make. Until that is known they wait; a headset or a
		// mouse has such an interface too, and is no instrument.
		d := w.byGroup[group]
		if d == nil || d.controller {
			w.orphans[handle] = group
			return later
		}
		reader, err := newConsumerReader(handle)
		if err != nil {
			return useless
		}
		deliver = func(d *Device) func([]byte) {
			return func(report []byte) {
				w.keys.Lock()
				defer w.keys.Unlock()
				for _, key := range reader.read(report) {
					if key.pressed {
						w.claims.saw(d)
					}
					w.put(d, key.code, key.pressed)
				}
			}
		}
	}
	if controller {
		if id.xinput && w.opts.SkipXInput {
			return useless
		}
		// A keyboard that also presents a game controller is two devices,
		// as it is on Linux.
		kind, typ, group = "Game controller", control.DeviceGamepad, "PAD:"+id.group
		if steam {
			// It is a mouse and a keyboard until it is told not to be,
			// and again whenever it comes back to its receiver.
			calm := func() { go w.steamCommand(path, steamLizardOff) }
			own := newSteamReader()
			own.connected = calm
			events(own)
			has = own.controls()
			calm()
		} else {
			pad, err := newPadReader(handle, layoutOf(id.vendor, id.product, id.xinput), info.usage == usageJoystick)
			if err != nil {
				return useless
			}
			events(pad)
			has = pad.controls
		}
	}
	// begin starts the reading of an interface that is read from the
	// device, once the device its events belong to is known.
	begin := func(d *Device) {
		if deliver == nil {
			return
		}
		d.mu.Lock()
		d.controls = append(d.controls, has...)
		d.mu.Unlock()
		stop, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return
		}
		// The goroutine closes its own copy; this one is the watcher's,
		// to set.
		var own windows.Handle
		self := windows.CurrentProcess()
		if err := windows.DuplicateHandle(self, stop, self, &own, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
			windows.CloseHandle(stop)
			return
		}
		w.followers[handle] = &follower{stop: stop}
		go w.follow(path, deliver(d), own, d.info.Name)
	}
	if d := w.byGroup[group]; d != nil {
		w.byHandle[handle] = d
		d.handles++
		begin(d)
		if steam {
			d.mu.Lock()
			d.steam = append(d.steam, path)
			d.mu.Unlock()
		}
		return taken
	}
	// Some devices pad the name they give themselves with spaces.
	name := strings.TrimSpace(productName(path))
	if name == "" {
		name = kind
		if id.vendor != 0 {
			name = fmt.Sprintf("%s %04x:%04x", kind, id.vendor, id.product)
		}
	}
	d := &Device{
		watcher:    w,
		group:      group,
		handles:    1,
		controller: controller,
		queue:      newQueue(),
		down:       map[uint16]bool{},
		info: control.DeviceInfo{
			Hardware: control.HardwareID{Vendor: id.vendor, Product: id.product},
			Name:     name,
			Location: id.group,
			Type:     typ,
		},
	}
	if steam {
		d.steam = []string{path}
	}
	w.byHandle[handle] = d
	w.byGroup[group] = d
	begin(d)
	if !controller {
		w.keys.Lock()
		w.claims.add(d)
		w.keys.Unlock()
	}
	select {
	case w.devices <- d:
	default:
		// Nobody takes devices; this one cannot be used.
		w.forget(d)
		d.end(ErrClosed)
	}
	return taken
}

// remove handles an interface that went away. The device ends with its
// last interface.
func (w *Watcher) remove(handle uintptr) {
	delete(w.rejected, handle)
	d := w.byHandle[handle]
	if d == nil {
		return
	}
	delete(w.byHandle, handle)
	w.unfollow(handle)
	if d.handles--; d.handles > 0 {
		return
	}
	w.forget(d)
	d.end(ErrDisconnected)
}

func (w *Watcher) forget(d *Device) {
	delete(w.byGroup, d.group)
	w.keys.Lock()
	w.claims.remove(d)
	w.keys.Unlock()
	for handle, other := range w.byHandle {
		if other == d {
			delete(w.byHandle, handle)
			w.unfollow(handle)
		}
	}
}

// unfollow ends the reading of an interface, if it is being read.
func (w *Watcher) unfollow(handle uintptr) {
	if f := w.followers[handle]; f != nil {
		windows.SetEvent(f.stop)
		windows.CloseHandle(f.stop)
		delete(w.followers, handle)
	}
}

// input handles one message from Raw Input: a key.
func (w *Watcher) input(lParam uintptr) {
	headerSize := unsafe.Sizeof(rawInputHeader{})
	var size uint32
	procGetRawInputData.Call(lParam, ridInput, 0, uintptr(unsafe.Pointer(&size)), headerSize)
	if uintptr(size) < headerSize {
		return
	}
	if int(size) > len(w.buf) {
		w.buf = make([]byte, size)
	}
	r, _, _ := procGetRawInputData.Call(lParam, ridInput, uintptr(unsafe.Pointer(&w.buf[0])), uintptr(unsafe.Pointer(&size)), headerSize)
	if int32(r) <= 0 || uintptr(r) < headerSize {
		return
	}
	data := w.buf[:r]
	header := (*rawInputHeader)(unsafe.Pointer(&data[0]))
	if header.typ != rimTypeKeyboard {
		return
	}
	d := w.byHandle[header.device]
	if d == nil {
		// Input from a device that was not announced: take it in now.
		// Keys that programs type have no device and stay unknown.
		w.add(header.device)
		if d = w.byHandle[header.device]; d == nil {
			return
		}
	}
	if body := data[headerSize:]; uintptr(len(body)) >= unsafe.Sizeof(rawKeyboard{}) {
		w.key(d, (*rawKeyboard)(unsafe.Pointer(&body[0])))
	}
}

// key handles one key event.
func (w *Watcher) key(d *Device, raw *rawKeyboard) {
	// Windows marks with this virtual key code what is no key by itself:
	// the second half of Pause, which would read as Num Lock, and the
	// shifts a keyboard puts around some keys.
	if raw.vKey == 0xFF {
		return
	}
	code, ok := keyCode(raw.makeCode, raw.flags)
	if !ok {
		return
	}
	w.keys.Lock()
	defer w.keys.Unlock()
	w.claims.saw(d)
	w.put(d, code, raw.flags&flagBreak == 0)
}

// swallowed handles a key the hook kept from other programs. The hook does
// not tell the keyboard; see [claims].
func (w *Watcher) swallowed(code uint16, pressed bool) {
	w.keys.Lock()
	defer w.keys.Unlock()
	if d, ok := w.claims.owner(code, pressed, takesKeys); ok {
		w.put(d, code, pressed)
	}
}

// nextOwner returns the keyboard a press of the key would be given, were
// the hook to swallow it, or nil for none: whether that keyboard opens the
// key decides whether it is let through instead.
func (w *Watcher) nextOwner(code uint16) any {
	w.keys.Lock()
	defer w.keys.Unlock()
	if d, ok := w.claims.next(code, takesKeys); ok {
		return d
	}
	return nil
}

// takesKeys tells whether a keyboard keeps keys from other programs.
func takesKeys(d *Device) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.grabbed || d.passing
}

// put delivers a key event of a keyboard. The caller holds w.keys.
func (w *Watcher) put(d *Device, code uint16, pressed bool) {
	if d.down[code] == pressed {
		return // a held key repeating, or a release without a press
	}
	if pressed {
		d.down[code] = true
	} else {
		delete(d.down, code)
	}
	value := 0.0
	if pressed {
		value = 1
	}
	d.queue.put(control.Event{Code: control.Key(code), Value: value, Time: time.Now()})
}

// consumerReader reads the reports of an interface of consumer controls:
// the media keys of a keyboard.
type consumerReader struct {
	preparsed []byte
	usages    []uint16
	keys      consumerKeys
}

func newConsumerReader(handle uintptr) (*consumerReader, error) {
	preparsed, err := preparsedData(handle)
	if err != nil {
		return nil, err
	}
	return &consumerReader{preparsed: preparsed, usages: make([]uint16, 32)}, nil
}

// preparsedData returns the description Windows prepared of an interface
// from the device's own, which the functions of hid.dll read reports with.
func preparsedData(handle uintptr) ([]byte, error) {
	var n uint32
	procGetRawInputDeviceInfo.Call(handle, ridiPreparsedData, 0, uintptr(unsafe.Pointer(&n)))
	if n == 0 {
		return nil, errors.New("interface has no descriptor")
	}
	buf := make([]byte, n)
	if got, _, err := procGetRawInputDeviceInfo.Call(handle, ridiPreparsedData, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); int32(got) <= 0 {
		return nil, fmt.Errorf("reading the interface descriptor: %w", err)
	}
	return buf, nil
}

// read returns the keys a report presses and lets go of.
func (r *consumerReader) read(report []byte) []keyChange {
	if len(report) == 0 {
		return nil
	}
	count := uint32(len(r.usages))
	status, _, _ := procHidGetUsages.Call(hidpInput, pageConsumer, 0, uintptr(unsafe.Pointer(&r.usages[0])), uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&r.preparsed[0])), uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
	if uint32(status) != hidpStatusSuccess {
		return nil
	}
	return r.keys.update(r.usages[:min(int(count), len(r.usages))])
}

// padReader reads the reports of one interface of a game controller. What
// a report means is described by data Windows prepared from the
// controller's own description; functions of hid.dll read a report with
// it.
type padReader struct {
	// controls are the buttons and axes the controller declares.
	controls  []control.Input
	preparsed []byte
	pad       *pad
	usages    []uint16
	// byIndex tells the axis of the pad, by the index Windows gave the
	// value. A controller may have several values of one usage, four hats
	// for instance, and only the index tells them apart.
	byIndex map[uint16]int
	items   []hidpData
	// arrays holds the values a controller declares as several of one
	// usage in a row, which Windows reports in one piece.
	arrays []valueArray
}

// valueArray is count values of one usage, the axes from first on.
type valueArray struct {
	page, usage uint16
	bits, count uint16
	first       int
	buf         []byte
}

func newPadReader(handle uintptr, l layout, joystick bool) (*padReader, error) {
	preparsed, err := preparsedData(handle)
	if err != nil {
		return nil, err
	}
	r := &padReader{preparsed: preparsed, pad: newPad(l, joystick), usages: make([]uint16, 256), byIndex: map[uint16]int{}}
	var caps hidpCaps
	if status, _, _ := procHidGetCaps.Call(r.data(), uintptr(unsafe.Pointer(&caps))); uint32(status) != hidpStatusSuccess {
		return nil, errors.New("unsupported controller descriptor")
	}
	if caps.inputValueCaps > 0 {
		values := make([]hidpValueCaps, caps.inputValueCaps)
		count := caps.inputValueCaps
		status, _, _ := procHidGetValueCaps.Call(hidpInput, uintptr(unsafe.Pointer(&values[0])), uintptr(unsafe.Pointer(&count)), r.data())
		if uint32(status) != hidpStatusSuccess {
			return nil, errors.New("failed to list controller axes")
		}
		values = values[:min(int(count), len(values))]
		// Windows lists the values backwards. In the order of their
		// indexes they are as the controller declares them, which is the
		// order Linux numbers a second slider or hat in.
		slices.SortStableFunc(values, func(a, b hidpValueCaps) int { return int(a.dataIndexMin) - int(b.dataIndexMin) })
		for _, v := range values {
			if v.isRange == 0 && v.reportCount > 1 {
				array := valueArray{page: v.usagePage, usage: v.usageMin, bits: v.bitSize, count: v.reportCount, first: len(r.pad.axes)}
				for range v.reportCount {
					if !r.pad.addAxis(v.usagePage, v.usageMin, v.bitSize, v.logicalMin, v.logicalMax) {
						array.count = uint16(len(r.pad.axes) - array.first)
						break
					}
				}
				if array.count > 0 {
					array.buf = make([]byte, (int(v.bitSize)*int(v.reportCount)+7)/8)
					r.arrays = append(r.arrays, array)
				}
				continue
			}
			last := v.usageMin
			if v.isRange != 0 {
				last = v.usageMax
			}
			for usage := v.usageMin; usage >= v.usageMin && usage <= last; usage++ {
				if r.pad.addAxis(v.usagePage, usage, v.bitSize, v.logicalMin, v.logicalMax) {
					r.byIndex[v.dataIndexMin+(usage-v.usageMin)] = len(r.pad.axes) - 1
				}
				if usage == 0xffff {
					break
				}
			}
		}
	}
	if n, _, _ := procHidMaxDataListLength.Call(hidpInput, r.data()); n > 0 {
		r.items = make([]hidpData, n)
	}
	// The buttons the controller declares, for listing them before any
	// is pressed. A controller that cannot say has them listed as they
	// are pressed.
	if caps.inputButtonCaps > 0 {
		buttons := make([]hidpButtonCaps, caps.inputButtonCaps)
		count := caps.inputButtonCaps
		status, _, _ := procHidGetButtonCaps.Call(hidpInput, uintptr(unsafe.Pointer(&buttons[0])), uintptr(unsafe.Pointer(&count)), r.data())
		if uint32(status) == hidpStatusSuccess {
			first, last := uint16(0), uint16(0)
			for _, b := range buttons[:min(int(count), len(buttons))] {
				if b.usagePage != pageButton {
					continue
				}
				lo, hi := b.usageMin, b.usageMin
				if b.isRange != 0 {
					hi = b.usageMax
				}
				if first == 0 || lo < first {
					first = lo
				}
				last = max(last, hi)
			}
			if first != 0 {
				r.controls = r.pad.has(first, last)
			}
		}
	}
	if r.controls == nil {
		r.controls = r.pad.has(1, 0) // the axes alone
	}
	return r, nil
}

func (r *padReader) data() uintptr { return uintptr(unsafe.Pointer(&r.preparsed[0])) }

// read returns the events of one report. A controller may send several
// kinds of report; a question about a control that is not in this one is
// answered with a failure, and that control keeps its state.
func (r *padReader) read(report []byte, at time.Time) []control.Event {
	if len(report) == 0 {
		return nil
	}
	data, size := uintptr(unsafe.Pointer(&report[0])), uintptr(len(report))
	var events []control.Event

	count := uint32(len(r.usages))
	status, _, _ := procHidGetUsages.Call(hidpInput, pageButton, 0, uintptr(unsafe.Pointer(&r.usages[0])), uintptr(unsafe.Pointer(&count)), r.data(), data, size)
	if uint32(status) == hidpStatusSuccess {
		events = r.pad.buttons(r.usages[:min(int(count), len(r.usages))], at)
	}
	for _, a := range r.arrays {
		status, _, _ := procHidGetUsageValueArray.Call(hidpInput, uintptr(a.page), 0, uintptr(a.usage), uintptr(unsafe.Pointer(&a.buf[0])), uintptr(len(a.buf)), r.data(), data, size)
		if uint32(status) != hidpStatusSuccess {
			continue
		}
		for i := range int(a.count) {
			events = append(events, r.pad.value(a.first+i, bitField(a.buf, i*int(a.bits), int(a.bits)), at)...)
		}
	}
	if len(r.items) == 0 {
		return events
	}
	count = uint32(len(r.items))
	status, _, _ = procHidGetData.Call(hidpInput, uintptr(unsafe.Pointer(&r.items[0])), uintptr(unsafe.Pointer(&count)), r.data(), data, size)
	if uint32(status) != hidpStatusSuccess {
		return events
	}
	for _, item := range r.items[:min(int(count), len(r.items))] {
		if i, ok := r.byIndex[item.index]; ok {
			events = append(events, r.pad.value(i, item.value, at)...)
		}
	}
	return events
}

var (
	_ input.Device    = (*Device)(nil)
	_ input.Passer    = (*Device)(nil)
	_ input.Describer = (*Device)(nil)
)

// Device is one keyboard or game controller. It implements [input.Device],
// [input.Passer], [input.Describer] and [input.Resyncer].
type Device struct {
	watcher *Watcher
	info    control.DeviceInfo
	group   string
	queue   *queue
	// controller is set for a game controller.
	controller bool

	// handles belongs to the window's thread; down is guarded by the
	// watcher's keys.
	handles int
	down    map[uint16]bool

	mu      sync.Mutex
	err     error
	grabbed bool
	passing bool
	sharing bool // some keys are let through the grab
	// steam holds the paths of the interfaces of a Steam Controller,
	// which is made a mouse and keyboard again when the device ends.
	steam []string
	// controls are the buttons and axes the interfaces of a game
	// controller declare; mu guards them.
	controls []control.Input
}

// llkhfExtended marks a key with the E0 prefix in what the hook is told.
const llkhfExtended = 0x01

// keyInput is INPUT with a KEYBDINPUT in it, as SendInput takes it on a
// 64-bit Windows: 40 bytes.
type keyInput struct {
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	extra uintptr
	_     [8]byte
}

const (
	inputKeyboard    = 1
	keyEventExtended = 0x0001
	keyEventKeyUp    = 0x0002
	keyEventScanCode = 0x0008
	sizeofKeyInput   = 40
	_                = uint(sizeofKeyInput - unsafe.Sizeof(keyInput{})) // both differences must
	_                = uint(unsafe.Sizeof(keyInput{}) - sizeofKeyInput) // be zero
)

// Pass lets the keys of every keyboard through to other programs except
// for the hidden ones. Like a grab, hiding cannot tell keyboards apart on
// Windows: the keys are hidden whichever keyboard they are pressed on, and
// the keys every passed keyboard hides are hidden together.
func (d *Device) Pass(hidden []control.Code) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	if d.controller {
		return errors.New("a game controller has no keys to hide")
	}
	d.watcher.gate.hide(d, keySet(hidden))
	if !d.passing {
		d.passing = true
		d.watcher.gate.hides.Add(1)
	}
	if d.grabbed {
		d.grabbed = false
		d.watcher.gate.grabs.Add(-1)
	}
	d.unshare()
	return nil
}

// Share keeps the keys from other programs like [Device.Grab], except for
// the open ones. As with a grab, Windows cannot tell keyboards apart here:
// a key is let through when the keyboard it would be given opens it (see
// [claims]), whichever keyboard it is pressed on.
func (d *Device) Share(open []control.Code) error {
	// The grab and the open keys are one step: a Release or an end that
	// came in between would not find the keys to take them back.
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.grab(); err != nil || d.controller {
		return err
	}
	d.sharing = true
	d.watcher.gate.letThrough(d, keySet(open))
	return nil
}

// keySet returns the numbers of the keys among codes.
func keySet(codes []control.Code) map[uint16]bool {
	set := make(map[uint16]bool, len(codes))
	for _, code := range codes {
		if code.Kind == control.KindKey {
			set[code.Num] = true
		}
	}
	return set
}

// unshare ends what Share added to a grab. The caller holds d.mu.
func (d *Device) unshare() {
	if d.sharing {
		d.sharing = false
		d.watcher.gate.letThrough(d, nil)
	}
}

// Type presses or releases a key for the other programs. What HIDI types
// itself is never swallowed, and does not come back to it as input.
func (d *Device) Type(key control.Code, down bool) error {
	scan, e0, ok := scanCode(key.Num)
	if key.Kind != control.KindKey || !ok {
		return fmt.Errorf("%v cannot be sent as a key press", key)
	}
	in := keyInput{typ: inputKeyboard, scan: scan, flags: keyEventScanCode}
	if e0 {
		in.flags |= keyEventExtended
	}
	if !down {
		in.flags |= keyEventKeyUp
	}
	if n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
		return fmt.Errorf("typing %v: %w", key, err)
	}
	return nil
}

// Info describes the device.
func (d *Device) Info() control.DeviceInfo { return d.info }

// Controls lists the buttons and axes a game controller declares. A
// keyboard lists none: its keys are known by what it is.
func (d *Device) Controls() []control.Input {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.controls)
}

// Events returns the channel the device's input arrives on.
func (d *Device) Events() <-chan control.Event { return d.queue.out }

// Err returns why Events was closed, or nil while it is open.
func (d *Device) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// Resync releases every key the keyboard reported down, for when Windows
// may have kept releases from HIDI: while another desktop has the input,
// the lock screen, the screen of Ctrl+Alt+Del or a prompt of the User
// Account Control, neither Raw Input nor the hook hears of the keys.
// Windows cannot tell what is down on one keyboard, so everything is
// released; a key that is really held is then not seen again until it is
// pressed again. The hook also forgets which presses it let through or
// swallowed, lest the next press of such a key be taken for a repeat.
//
// The media keys and game controllers are read from the devices
// themselves, which goes on whatever desktop has the input; their state
// is right as it is.
func (d *Device) Resync() {
	w := d.watcher
	w.keys.Lock()
	for code := range d.down {
		w.put(d, code, false)
	}
	w.claims.release(d)
	w.keys.Unlock()
	w.gate.forget.Store(true)
}

// Grab keeps the keys from other programs. Windows cannot do that for one
// keyboard alone, so while any keyboard is grabbed, none of them types. A
// key that is down when the grab begins is still released for the other
// programs.
//
// A game controller cannot be kept from other programs on Windows; for
// one, Grab does nothing.
func (d *Device) Grab() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.grab()
}

// grab is Grab for a caller that holds d.mu.
func (d *Device) grab() error {
	if d.err != nil {
		return d.err
	}
	if !d.grabbed && !d.controller {
		d.grabbed = true
		d.watcher.gate.grabs.Add(1)
	}
	d.unpass()
	d.unshare()
	return nil
}

func (d *Device) unpass() {
	if d.passing {
		d.passing = false
		d.watcher.gate.hides.Add(-1)
		d.watcher.gate.hide(d, nil)
	}
}

// Release ends the grab.
func (d *Device) Release() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ungrab()
	return nil
}

func (d *Device) ungrab() {
	d.unpass()
	d.unshare()
	if d.grabbed {
		d.grabbed = false
		d.watcher.gate.grabs.Add(-1)
	}
}

// end stops the device for the given reason, once.
func (d *Device) end(reason error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return
	}
	d.err = reason
	d.ungrab()
	d.queue.close()
	// A controller that is still there goes back to being a mouse and a
	// keyboard, as it was found.
	if !errors.Is(reason, ErrDisconnected) {
		for _, path := range d.steam {
			go d.watcher.steamCommand(path, steamLizardOn)
		}
	}
}

// openCaps asks a device opened as a file what it declares, for the
// lengths of its reports.
func openCaps(h windows.Handle) (hidpCaps, bool) {
	var caps hidpCaps
	var preparsed uintptr
	if r, _, _ := procHidGetPreparsedData.Call(uintptr(h), uintptr(unsafe.Pointer(&preparsed))); r&0xff == 0 || preparsed == 0 {
		return caps, false
	}
	defer procHidFreePreparsedData.Call(preparsed)
	status, _, _ := procHidGetCaps.Call(preparsed, uintptr(unsafe.Pointer(&caps)))
	return caps, uint32(status) == hidpStatusSuccess
}

// steamCommand sends commands to a Steam Controller, each in a feature
// report of its own. A controller that is asleep or out of reach does not
// take them; it is told again when it comes back.
func (w *Watcher) steamCommand(path string, commands [][]byte) {
	fail := func(err error) {
		if w.opts.Problem != nil {
			w.opts.Problem("Steam Controller", fmt.Errorf("failed to switch mouse and keyboard emulation: %w", err))
		}
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		// Windows answers some questions for a handle that may neither
		// read nor write; this may be one of them.
		if h, err = windows.CreateFile(p, 0, share, nil, windows.OPEN_EXISTING, 0, 0); err != nil {
			fail(err)
			return
		}
	}
	defer windows.CloseHandle(h)
	// The report has the length the device declares.
	length := 0
	if caps, ok := openCaps(h); ok {
		length = int(caps.featureReportLength)
	}
	for _, command := range commands {
		report := steamFeature(command, length)
		// The controller is slow to take one now and then; the kernel's
		// driver tries again too.
		var sent bool
		var last error
		for range 5 {
			r, _, err := procHidSetFeature.Call(uintptr(h), uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
			if r&0xff != 0 {
				sent = true
				break
			}
			last = err
			time.Sleep(20 * time.Millisecond)
		}
		if !sent {
			fail(last)
			return
		}
	}
}

// Close stops delivering the device's input and ends a grab. The device
// is delivered again if it is unplugged and plugged back in.
func (d *Device) Close() error {
	d.end(ErrClosed)
	return nil
}

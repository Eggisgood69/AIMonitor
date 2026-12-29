package main

// 直接呼叫 Windows 的 UI Automation（COM）讀畫面，不經過 .NET。
// 1.19.15 以前是 PowerShell + .NET 的 UI Automation：每拿回一個元素就漏約 0.2 KB，GC 也收不回來，開一天吃掉好幾 GB。
// 直接呼叫的話用完 release 就真的放掉（2026-12-29 實測連讀 3 分鐘持平，也快三倍）。
// 每個 find / window / walker 拿到的元素都要 release。只能在同一條執行緒用（scanLoop 已經 LockOSThread）

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM 物件：第一個欄位是函式表。順序照 Windows SDK 的 UIAutomationClient.h
type comObj struct{ vt *[96]uintptr }

const (
	vtRelease = 2

	uiaElementFromHandle = 6 // IUIAutomation
	uiaRawViewWalker     = 16
	uiaCreateCache       = 20
	uiaPropertyCondition = 23
	uiaAndCondition      = 25
	uiaOrCondition       = 28

	elFindAllCache   = 8 // IUIAutomationElement
	elCurrentValue   = 10
	elCachedValueEx  = 13
	elCachedRect     = 75
	arrLength        = 3 // IUIAutomationElementArray
	arrGet           = 4
	cacheAddProperty = 3 // IUIAutomationCacheRequest
	walkParent       = 3 // IUIAutomationTreeWalker
	walkFirstChild   = 4
	walkPrevSibling  = 7

	accLocation = 22 // IAccessible
	accHitTest  = 24

	propControlType = 30003
	propName        = 30005
	propClassName   = 30012
	propIsOffscreen = 30022
	propValue       = 30045
	propIsSelected  = 30079
	propToggleState = 30086
	propRuntimeID   = 30000
	propAria        = 30102

	scopeDescendants = 4
)

var (
	clsidUIA = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidUIA   = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}

	iidAccessible = windows.GUID{Data1: 0x618736e0, Data2: 0x3c3d, Data3: 0x11cf, Data4: [8]byte{0x81, 0x0c, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	oleacc        = windows.NewLazySystemDLL("oleacc.dll")
	procAccWindow = oleacc.NewProc("AccessibleObjectFromWindow")

	ole32            = windows.NewLazySystemDLL("ole32.dll")
	procCoCreate     = ole32.NewProc("CoCreateInstance")
	oleaut32         = windows.NewLazySystemDLL("oleaut32.dll")
	procVariantClear = oleaut32.NewProc("VariantClear")
)

// uintptrescapes：參數裡轉成 uintptr 的位址，呼叫期間不會被 Go 搬走或回收（跟 LazyProc.Call 一樣）。
// 只對「直接寫在這個呼叫裡」的轉換有效，不要先存成變數再傳
//
//go:uintptrescapes
func (o *comObj) call(i int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vt[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return syscall.Errno(r)
	}
	return nil
}

// 呼叫「最後一個參數是傳回物件」的函式（最多三個其他參數）
//
//go:uintptrescapes
func (o *comObj) get(i int, args ...uintptr) (out *comObj, err error) {
	switch len(args) {
	case 0:
		err = o.call(i, uintptr(unsafe.Pointer(&out)))
	case 1:
		err = o.call(i, args[0], uintptr(unsafe.Pointer(&out)))
	case 2:
		err = o.call(i, args[0], args[1], uintptr(unsafe.Pointer(&out)))
	default:
		err = o.call(i, args[0], args[1], args[2], uintptr(unsafe.Pointer(&out)))
	}
	return out, err
}

func (o *comObj) release() {
	if o != nil {
		syscall.SyscallN(o.vt[vtRelease], uintptr(unsafe.Pointer(o)))
	}
}

func releaseAll(list []*comObj) {
	for _, o := range list {
		o.release()
	}
}

type variant struct {
	vt         uint16
	_, _, _    uint16
	val, extra uint64
}

const (
	vtI4    = 3
	vtBSTR  = 8
	vtBool  = 11
	vtArray = 0x2000
)

func (v *variant) str() string {
	if v.vt != vtBSTR {
		return ""
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.val)))
}
func (v *variant) int() int   { return int(int32(v.val)) }
func (v *variant) bool() bool { return v.vt == vtBool && uint16(v.val) != 0 }
func (v *variant) clear()     { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

type rect struct{ l, t, r, b int32 }

type uia struct {
	auto, walker                      *comObj
	btn, edit, doc, claude, side, gpt *comObj // 要找哪些種類
	itemCache, docCache, gptCache     *comObj // 找的時候一起拿回來的屬性：一個一個問的話，每問一次都要 App 回應一次，App 的 CPU 會多很多
}

func newUIA() (*uia, error) {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return nil, fmt.Errorf("CoInitializeEx: %w", err)
	}
	u := &uia{}
	if r, _, _ := procCoCreate.Call(uintptr(unsafe.Pointer(&clsidUIA)), 0, 1, uintptr(unsafe.Pointer(&iidUIA)), uintptr(unsafe.Pointer(&u.auto))); int32(r) < 0 || u.auto == nil {
		return nil, fmt.Errorf("CUIAutomation: %w", syscall.Errno(r))
	}
	var err error
	keep := func(o *comObj, e error) *comObj {
		if e != nil && err == nil {
			err = e
		}
		if o == nil && err == nil {
			err = fmt.Errorf("UI Automation 沒有回傳物件")
		}
		return o
	}
	any := func(types ...int) *comObj {
		var c *comObj
		for _, t := range types {
			n := keep(u.typeCond(t))
			if c != nil && n != nil {
				both := keep(u.auto.get(uiaOrCondition, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(n))))
				c.release()
				n.release()
				n = both
			}
			if err != nil {
				return nil
			}
			c = n
		}
		return c
	}
	cache := func(props ...int) *comObj {
		c := keep(u.auto.get(uiaCreateCache))
		for _, p := range props {
			if err == nil {
				err = c.call(cacheAddProperty, uintptr(p))
			}
		}
		return c
	}
	u.walker = keep(u.auto.get(uiaRawViewWalker))
	u.btn, u.edit, u.doc = any(uiButton), any(uiEdit), any(uiDocument)
	u.claude, u.side = any(uiButton, uiStatusBar, uiRadioButton), any(uiStatusBar, uiRadioButton)
	u.gpt = any(uiButton, uiStatusBar, uiListItem, uiImage, uiDocument)
	u.itemCache = cache(propName, propControlType, propIsOffscreen, propClassName, propIsSelected, propToggleState)
	u.gptCache = cache(propName, propControlType, propIsOffscreen, propClassName, propIsSelected, propToggleState, propRuntimeID, propAria)
	u.docCache = cache(propValue, 30001 /* BoundingRectangle */)
	return u, err
}

func (u *uia) typeCond(t int) (*comObj, error) {
	v := variant{vt: vtI4, val: uint64(t)} // 64 位元的 VARIANT 傳值 = 傳一份複本的位址
	return u.auto.get(uiaPropertyCondition, propControlType, uintptr(unsafe.Pointer(&v)))
}

func (u *uia) window(h windows.HWND) (*comObj, error) {
	e, err := u.auto.get(uiaElementFromHandle, uintptr(h))
	if err == nil && e == nil {
		err = fmt.Errorf("no element")
	}
	return e, err
}

// root 底下所有符合的元素，照畫面上的順序
func (u *uia) find(root, cond, cache *comObj) ([]*comObj, error) {
	arr, err := root.get(elFindAllCache, scopeDescendants, uintptr(unsafe.Pointer(cond)), uintptr(unsafe.Pointer(cache)))
	if err != nil || arr == nil {
		return nil, err
	}
	defer arr.release()
	var n int32
	if err := arr.call(arrLength, uintptr(unsafe.Pointer(&n))); err != nil {
		return nil, err
	}
	out := make([]*comObj, 0, n)
	for i := int32(0); i < n; i++ {
		if e, err := arr.get(arrGet, uintptr(i)); err == nil && e != nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (e *comObj) cached(prop int) (v variant) {
	// 第二個參數 1 = 沒有這個屬性時不要給預設值（給的是另一種型別，下面的 str / bool 會當成沒有）
	if e.call(elCachedValueEx, uintptr(prop), 1, uintptr(unsafe.Pointer(&v))) != nil {
		return variant{}
	}
	return v
}
func (e *comObj) cachedStr(prop int) string {
	v := e.cached(prop)
	defer v.clear()
	return v.str()
}

// 現在的值（要問 App 一次）
func (e *comObj) currentStr(prop int) (string, error) {
	var v variant
	if err := e.call(elCurrentValue, uintptr(prop), uintptr(unsafe.Pointer(&v))); err != nil {
		return "", err
	}
	defer v.clear()
	return v.str(), nil
}
func (e *comObj) currentType() int {
	var v variant
	if e.call(elCurrentValue, propControlType, uintptr(unsafe.Pointer(&v))) != nil {
		return 0
	}
	defer v.clear()
	return v.int()
}

// find(…, itemCache) 拿到的元素 → 判斷規則要的資料
func (e *comObj) node() uiNode {
	t, off, sel := e.cached(propControlType), e.cached(propIsOffscreen), e.cached(propIsSelected)
	n := uiNode{typ: t.int(), name: strings.TrimSuffix(e.cachedStr(propName), "\n"), class: e.cachedStr(propClassName), off: off.bool(), sel: sel.bool()}
	if sel.vt != vtBool { // 沒有「選取」的才看「切換」
		tog := e.cached(propToggleState)
		n.sel = tog.vt == vtI4 && tog.int() == 1
		tog.clear()
	}
	t.clear()
	off.clear()
	sel.clear()
	return n
}

// find(…, gptCache) 拿到的：多了列的編號、是不是正在看的
func (e *comObj) gptNode() uiNode {
	n := e.node()
	if n.typ == uiListItem || n.typ == uiDocument {
		n.id = e.cachedInts(propRuntimeID)
	}
	if n.typ == uiListItem || n.typ == uiButton {
		n.cur = gptCurRE.MatchString(e.cachedStr(propAria))
	}
	return n
}

// 視窗縮到工作列（或收進系統匣、整個被蓋住）時，App 不會把畫面的變化送給 UI Automation，讀到的一直是舊的：
// 早就寫完了還是「處理中」，燈一直不變（2026-12-29 實測 ChatGPT App 縮小時 90 秒都沒變）。
// 問網頁一次「這個位置是什麼」（accHitTest：不點、不動滑鼠、不改畫面），App 就會順便把累積的變化送出來，下一次掃描讀得到。
// h = 網頁本身的視窗（webWindow）
func nudge(h windows.HWND) {
	const objidClient = 0xFFFFFFFC
	var acc *comObj
	if r, _, _ := procAccWindow.Call(uintptr(h), objidClient, uintptr(unsafe.Pointer(&iidAccessible)), uintptr(unsafe.Pointer(&acc))); int32(r) < 0 || acc == nil {
		return
	}
	defer acc.release()
	self := variant{vt: vtI4} // 0 = 它自己
	var x, y, w, ht int32
	if acc.call(accLocation, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)), uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&ht)), uintptr(unsafe.Pointer(&self))) != nil {
		return
	}
	var out variant
	if acc.call(accHitTest, uintptr(x+w/2), uintptr(y+ht/2), uintptr(unsafe.Pointer(&out))) == nil {
		out.clear()
	}
}

// 元素的編號 → 它所在的網頁視窗（編號的第二段）。不是網頁的是 0
func webWindow(id string) windows.HWND {
	f := strings.SplitN(id, ".", 3)
	if len(f) < 3 {
		return 0
	}
	n, err := strconv.ParseInt(f[1], 10, 64)
	h := windows.HWND(uint32(n))
	var class [64]uint16
	if _, e := windows.GetClassName(h, &class[0], int32(len(class))); err != nil || e != nil || windows.UTF16ToString(class[:]) != "Chrome_RenderWidgetHostHWND" {
		return 0
	}
	return h
}

// 整數陣列的屬性 → 「42.123.4」。SAFEARRAY：資料位址在第 16 個位元組，個數在第 24 個
func (e *comObj) cachedInts(prop int) string {
	v := e.cached(prop)
	defer v.clear()
	if v.vt != vtArray|vtI4 || v.val == 0 {
		return ""
	}
	arr := *(*unsafe.Pointer)(unsafe.Pointer(&v.val))
	data, n := *(*unsafe.Pointer)(unsafe.Add(arr, 16)), *(*uint32)(unsafe.Add(arr, 24))
	if data == nil || n > 64 {
		return ""
	}
	var b strings.Builder
	for i, x := range unsafe.Slice((*int32)(data), n) {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strconv.Itoa(int(x)))
	}
	return b.String()
}

func (e *comObj) area() float64 {
	var r rect
	if e.call(elCachedRect, uintptr(unsafe.Pointer(&r))) != nil {
		return 0
	}
	return float64(r.r-r.l) * float64(r.b-r.t)
}
func (u *uia) parent(e *comObj) *comObj {
	p, _ := u.walker.get(walkParent, uintptr(unsafe.Pointer(e)))
	return p
}
func (u *uia) firstChild(e *comObj) *comObj {
	p, _ := u.walker.get(walkFirstChild, uintptr(unsafe.Pointer(e)))
	return p
}
func (u *uia) prevSibling(e *comObj) *comObj {
	p, _ := u.walker.get(walkPrevSibling, uintptr(unsafe.Pointer(e)))
	return p
}

// 按鈕的名稱；不是按鈕 = 空的
func (e *comObj) buttonName() string {
	if e == nil || e.currentType() != uiButton {
		return ""
	}
	s, _ := e.currentStr(propName)
	return s
}

// Claude App 側邊欄的狀態是哪個對話的：旁邊（前一個）或外面那顆按鈕
func (u *uia) claudeRowTitle(e *comObj, status string) string {
	b := u.prevSibling(e)
	for i := 0; i < 3 && b != nil && b.currentType() != uiButton; i++ {
		from := b
		if i == 0 {
			from = e
		}
		p := u.parent(from)
		b.release()
		b = p
	}
	defer b.release()
	return cutRowStatus(b.buttonName(), status)
}

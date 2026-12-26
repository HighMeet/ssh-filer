package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// rdHelperScript 是被控端桌面辅助程序（Python + PyGObject）：
// 负责 X11 剪贴板读写/变化监听，以及通过 StatusNotifierItem 注册常驻托盘，支持托盘一键撤销/断开。
const rdHelperScript = `#!/usr/bin/env python3
# -*- coding: utf-8 -*-
import sys, os, json, threading
# 脚本已由 Python 完整读入并编译，启动后立即删除自身，避免异常退出时在 /tmp 残留脚本文件
try:
    os.unlink(sys.argv[0])
except OSError:
    pass
import gi
gi.require_version('Gtk', '3.0')
gi.require_version('Gdk', '3.0')
from gi.repository import Gtk, Gdk, Gio, GLib

BUS_NAME = 'org.filebridge.RemoteControl'
OBJ_PATH = '/StatusNotifierItem'
MENU_PATH = '/MenuBar'

out_lock = threading.Lock()
def emit(obj):
    line = json.dumps(obj, ensure_ascii=False)
    with out_lock:
        sys.stdout.write(line + '\n')
        sys.stdout.flush()

clipboard = Gtk.Clipboard.get(Gdk.SELECTION_CLIPBOARD)
st = {
    'seen': None,
    'clip_auto': False,
    'clip_source': None,
    'state': 'readonly',
    'title': 'SSH 文件侠客 · 远程桌面（只读）',
    'desc': '当前为只读查看；点击图标可撤销远程控制',
    'icon': 'computer',
    'conn': None,
    'loop': None,
}

def read_clip():
    try:
        return clipboard.wait_for_text() or ''
    except Exception:
        return ''

def do_clip_get():
    emit({'event': 'clip_data', 'text': read_clip()})
    return False

def do_clip_set(text):
    try:
        clipboard.set_text(text, -1)
        if st['clip_source'] is not None:
            st['seen'] = text
        clipboard.store()
        emit({'event': 'clip_ack', 'ok': True, 'message': ''})
    except Exception as e:
        emit({'event': 'clip_ack', 'ok': False, 'message': str(e)})
    return False

def poll_clip():
    source, seen = st['clip_source'], st['seen']
    try:
        txt = clipboard.wait_for_text() or ''
    except Exception:
        return True
    # wait_for_text 会运行嵌套主循环，期间可能已撤权、重启轮询或手动写入。
    if source != st['clip_source']:
        return False
    if seen != st['seen']:
        return True
    st['seen'] = txt
    if seen is not None and txt != seen:
        emit({'event': 'clip_change', 'text': txt})
    return True

def update_clip_poll():
    enabled = st['clip_auto'] and st['state'] == 'granted'
    if enabled == (st['clip_source'] is not None):
        return
    st['seen'] = None
    if enabled:
        st['clip_source'] = GLib.timeout_add(600, poll_clip)
    else:
        GLib.source_remove(st['clip_source'])
        st['clip_source'] = None

def set_clip_auto(enabled):
    st['clip_auto'] = enabled
    update_clip_poll()
    return False

def pub_title():
    if st['state'] == 'granted':
        return 'SSH 文件侠客 · 控制中'
    if st['state'] == 'pending':
        return 'SSH 文件侠客 · 等待确认'
    return 'SSH 文件侠客 · 远程桌面（只读）'

def pub_desc():
    if st['state'] == 'granted':
        return '远程控制进行中；点击托盘图标立即撤销控制'
    if st['state'] == 'pending':
        return '有远程控制请求等待确认；点击托盘图标可拒绝'
    return '当前为只读查看；点击托盘图标可撤销/拒绝控制'

def pub_icon():
    if st['state'] in ('granted', 'pending'):
        return 'dialog-warning'
    return 'computer'

def update_tray_state(new_state):
    st['state'] = new_state
    update_clip_poll()
    st['title'] = pub_title()
    st['desc'] = pub_desc()
    st['icon'] = pub_icon()
    conn = st['conn']
    if conn is not None:
        try:
            for sig in ('NewTitle', 'NewIcon', 'NewToolTip', 'NewStatus'):
                conn.emit_signal(None, OBJ_PATH, 'org.kde.StatusNotifierItem', sig, None)
        except Exception:
            pass
    return False

SNI_XML = """
<node>
  <interface name="org.kde.StatusNotifierItem">
    <method name="ContextMenu"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
    <method name="Activate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
    <method name="SecondaryActivate"><arg type="i" direction="in"/><arg type="i" direction="in"/></method>
    <method name="Scroll"><arg type="i" direction="in"/><arg type="s" direction="in"/></method>
    <signal name="NewTitle"/>
    <signal name="NewIcon"/>
    <signal name="NewAttentionIcon"/>
    <signal name="NewOverlayIcon"/>
    <signal name="NewToolTip"/>
    <signal name="NewStatus"><arg type="s"/></signal>
    <property name="Category" type="s" access="read"/>
    <property name="Id" type="s" access="read"/>
    <property name="Title" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="WindowId" type="i" access="read"/>
    <property name="IconThemePath" type="s" access="read"/>
    <property name="IconName" type="s" access="read"/>
    <property name="IconPixmap" type="a(iiay)" access="read"/>
    <property name="OverlayIconName" type="s" access="read"/>
    <property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionIconName" type="s" access="read"/>
    <property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionMovieName" type="s" access="read"/>
    <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
    <property name="ItemIsMenu" type="b" access="read"/>
    <property name="Menu" type="o" access="read"/>
  </interface>
</node>
"""

MENU_XML = """
<node>
  <interface name="com.canonical.dbusmenu">
    <method name="GetLayout">
      <arg type="i" direction="in" name="parentId"/>
      <arg type="i" direction="in" name="recursionDepth"/>
      <arg type="as" direction="in" name="propertyNames"/>
      <arg type="u" direction="out" name="revision"/>
      <arg type="(ia{sv}av)" direction="out" name="layout"/>
    </method>
    <method name="GetGroupProperties">
      <arg type="ai" direction="in" name="ids"/>
      <arg type="as" direction="in" name="propertyNames"/>
      <arg type="a(ia{sv})" direction="out" name="properties"/>
    </method>
    <method name="GetProperty">
      <arg type="i" direction="in" name="id"/>
      <arg type="s" direction="in" name="propertyName"/>
      <arg type="v" direction="out" name="value"/>
    </method>
    <method name="Event">
      <arg type="i" direction="in" name="id"/>
      <arg type="s" direction="in" name="eventId"/>
      <arg type="v" direction="in" name="data"/>
      <arg type="u" direction="in" name="timestamp"/>
    </method>
    <method name="EventGroup">
      <arg type="a(isvu)" direction="in" name="events"/>
      <arg type="ai" direction="out" name="idErrors"/>
    </method>
    <method name="AboutToShow">
      <arg type="i" direction="in" name="id"/>
      <arg type="b" direction="out" name="needsUpdate"/>
    </method>
    <method name="AboutToShowGroup">
      <arg type="ai" direction="in" name="ids"/>
      <arg type="ai" direction="out" name="updatesNeeded"/>
      <arg type="ai" direction="out" name="idErrors"/>
    </method>
    <property name="Version" type="u" access="read"/>
    <property name="TextDirection" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="IconThemePath" type="as" access="read"/>
    <signal name="ItemsPropertiesUpdated">
      <arg type="a(ia{sv})" direction="out"/>
      <arg type="a(ia{sv})" direction="out"/>
    </signal>
    <signal name="LayoutUpdated">
      <arg type="u" direction="out"/>
      <arg type="i" direction="out"/>
    </signal>
  </interface>
</node>
"""

def on_sni_method(conn, sender, path, iface, method, params, invocation):
    if method in ('Activate', 'SecondaryActivate'):
        emit({'event': 'revoke'})
        invocation.return_value(None)
        return
    invocation.return_value(None)

def on_sni_get_prop(conn, sender, path, iface, name):
    if name == 'Category':
        return GLib.Variant('s', 'ApplicationStatus')
    if name == 'Id':
        return GLib.Variant('s', 'filebridge')
    if name == 'Title':
        return GLib.Variant('s', st['title'])
    if name == 'Status':
        return GLib.Variant('s', 'Active')
    if name == 'WindowId':
        return GLib.Variant('i', 0)
    if name == 'IconThemePath':
        return GLib.Variant('s', '')
    if name == 'IconName':
        return GLib.Variant('s', st['icon'])
    if name in ('IconPixmap', 'OverlayIconPixmap', 'AttentionIconPixmap'):
        return GLib.Variant('a(iiay)', [])
    if name in ('OverlayIconName', 'AttentionIconName', 'AttentionMovieName'):
        return GLib.Variant('s', '')
    if name == 'ToolTip':
        return GLib.Variant('(sa(iiay)ss)', (st['icon'], [], st['title'], st['desc']))
    if name == 'ItemIsMenu':
        return GLib.Variant('b', False)
    if name == 'Menu':
        return GLib.Variant('o', MENU_PATH)
    return GLib.Variant('s', '')

def menu_children():
    def item(i, label):
        props = {
            'label': GLib.Variant('s', label),
            'enabled': GLib.Variant('b', True),
            'visible': GLib.Variant('b', True),
        }
        return GLib.Variant('(ia{sv}av)', (i, props, []))
    revoke_label = '撤销远程控制'
    if st['state'] == 'granted':
        revoke_label = '撤销远程控制（当前控制中）'
    return [item(1, revoke_label), item(2, '断开远程桌面')]

def on_menu_method(conn, sender, path, iface, method, params, invocation):
    if method == 'GetLayout':
        parent_id, depth, _names = params.unpack()
        if parent_id == 0:
            root = GLib.Variant('(ia{sv}av)', (0, {'children-display': GLib.Variant('s', 'submenu')}, menu_children()))
        else:
            root = GLib.Variant('(ia{sv}av)', (parent_id, {}, []))
        invocation.return_value(GLib.Variant('(u(ia{sv}av))', (2, (parent_id, {}, menu_children()) if parent_id == 0 else (parent_id, {}, []))))
        return
    if method == 'GetGroupProperties':
        ids, _names = params.unpack()
        out = []
        for i in ids:
            if i == 0:
                out.append((0, {'children-display': GLib.Variant('s', 'submenu')}))
            elif i == 1:
                out.append((1, {'label': GLib.Variant('s', '撤销远程控制'), 'enabled': GLib.Variant('b', True), 'visible': GLib.Variant('b', True)}))
            elif i == 2:
                out.append((2, {'label': GLib.Variant('s', '断开远程桌面'), 'enabled': GLib.Variant('b', True), 'visible': GLib.Variant('b', True)}))
        invocation.return_value(GLib.Variant('(a(ia{sv}))', (out,)))
        return
    if method == 'GetProperty':
        i, name = params.unpack()
        val = GLib.Variant('s', '')
        if name == 'label':
            val = GLib.Variant('s', '撤销远程控制' if i == 1 else ('断开远程桌面' if i == 2 else ''))
        elif name in ('enabled', 'visible'):
            val = GLib.Variant('b', True)
        elif name == 'children-display':
            val = GLib.Variant('s', 'submenu')
        invocation.return_value(GLib.Variant('(v)', (val,)))
        return
    if method in ('Event', 'EventGroup'):
        events = []
        if method == 'Event':
            i, event_id, _data, _ts = params.unpack()
            events = [(i, event_id)]
        else:
            raw = params.unpack()[0]
            events = [(e[0], e[1]) for e in raw]
        for i, event_id in events:
            if event_id == 'clicked':
                if i == 1:
                    emit({'event': 'revoke'})
                elif i == 2:
                    emit({'event': 'disconnect'})
        if method == 'Event':
            invocation.return_value(None)
        else:
            invocation.return_value(GLib.Variant('(ai)', ([],)))
        return
    if method == 'AboutToShow':
        invocation.return_value(GLib.Variant('(b)', (False,)))
        return
    if method == 'AboutToShowGroup':
        invocation.return_value(GLib.Variant('(aiai)', ([], [])))
        return
    invocation.return_value(None)

def on_menu_get_prop(conn, sender, path, iface, name):
    if name == 'Version':
        return GLib.Variant('u', 3)
    if name == 'TextDirection':
        return GLib.Variant('s', 'ltr')
    if name == 'Status':
        return GLib.Variant('s', 'normal')
    if name == 'IconThemePath':
        return GLib.Variant('as', [])
    return GLib.Variant('s', '')

def on_bus_acquired(conn, name):
    st['conn'] = conn
    sni = Gio.DBusNodeInfo.new_for_xml(SNI_XML).interfaces[0]
    conn.register_object(OBJ_PATH, sni, on_sni_method, on_sni_get_prop, None)
    menu = Gio.DBusNodeInfo.new_for_xml(MENU_XML).interfaces[0]
    conn.register_object(MENU_PATH, menu, on_menu_method, on_menu_get_prop, None)

def on_name_acquired(conn, name):
    try:
        conn.call_sync(
            'org.kde.StatusNotifierWatcher', '/StatusNotifierWatcher',
            'org.kde.StatusNotifierWatcher', 'RegisterStatusNotifierItem',
            GLib.Variant('(s)', (name,)), None, Gio.DBusCallFlags.NONE, 3000, None)
        emit({'event': 'tray', 'registered': True})
    except Exception as e:
        emit({'event': 'tray', 'registered': False, 'message': str(e)})

def on_name_lost(conn, name):
    emit({'event': 'tray', 'registered': False, 'message': 'bus name lost'})

def stdin_loop():
    for raw in sys.stdin:
        line = raw.strip()
        if not line:
            continue
        try:
            msg = json.loads(line)
        except Exception:
            continue
        t = msg.get('type')
        if t == 'clip_get':
            GLib.idle_add(do_clip_get)
        elif t == 'clip_set':
            text = msg.get('text') or ''
            GLib.idle_add(do_clip_set, text)
        elif t == 'clip_auto':
            GLib.idle_add(set_clip_auto, msg.get('enabled') is True)
        elif t == 'tray_state':
            GLib.idle_add(update_tray_state, msg.get('state') or 'readonly')
        elif t == 'quit':
            if st['loop'] is not None:
                GLib.idle_add(st['loop'].quit)
            break

def main():
    loop = GLib.MainLoop()
    st['loop'] = loop
    if not os.environ.get('DBUS_SESSION_BUS_ADDRESS'):
        bus = '/run/user/%d/bus' % os.getuid()
        if os.path.exists(bus):
            os.environ['DBUS_SESSION_BUS_ADDRESS'] = 'unix:path=' + bus
    Gio.bus_own_name(Gio.BusType.SESSION, BUS_NAME, Gio.BusNameOwnerFlags.NONE, on_bus_acquired, on_name_acquired, on_name_lost)
    threading.Thread(target=stdin_loop, daemon=True).start()
    emit({'event': 'ready'})
    loop.run()

if __name__ == '__main__':
    main()
`

type rdHelperEvent struct {
	Event      string `json:"event"`
	Text       string `json:"text"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
	Registered bool   `json:"registered"`
}

type rdHelper struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan rdHelperEvent
	stderr *rdLimitedBuffer
	script string
	mu     sync.Mutex
	closed bool
	once   sync.Once
}

func startRDHelper(a *rdAgent) (*rdHelper, error) {
	if _, err := exec.LookPath("python3"); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp("", "filebridge-rd-helper-*.py")
	if err != nil {
		return nil, err
	}
	scriptPath := f.Name()
	_ = f.Chmod(0600)
	if _, err := f.WriteString(rdHelperScript); err != nil {
		_ = f.Close()
		_ = os.Remove(scriptPath)
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(scriptPath)
		return nil, err
	}
	cmd := exec.Command("python3", scriptPath)
	rdSetPdeathsig(cmd)
	env := rdWithEnv(os.Environ(), a.display, a.xauth)
	hasDbus := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=") && len(kv) > len("DBUS_SESSION_BUS_ADDRESS=") {
			hasDbus = true
			break
		}
	}
	uid := os.Getuid()
	busPath := fmt.Sprintf("/run/user/%d/bus", uid)
	if !hasDbus {
		if _, err := os.Stat(busPath); err == nil {
			env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+busPath)
		}
	}
	env = append(env, "PYTHONUNBUFFERED=1", fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid))
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = os.Remove(scriptPath)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.Remove(scriptPath)
		return nil, err
	}
	stderr := &rdLimitedBuffer{Limit: 2048}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = os.Remove(scriptPath)
		return nil, err
	}
	h := &rdHelper{cmd: cmd, stdin: stdin, events: make(chan rdHelperEvent, 64), stderr: stderr, script: scriptPath}
	go h.readLoop(stdout)
	return h, nil
}

func (h *rdHelper) readLoop(r io.Reader) {
	defer close(h.events)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		var ev rdHelperEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil || ev.Event == "" {
			continue
		}
		select {
		case h.events <- ev:
		default:
		}
	}
}

func (h *rdHelper) send(obj map[string]any) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.stdin == nil {
		return
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return
	}
	_, _ = h.stdin.Write(append(b, '\n'))
}

func (h *rdHelper) close() {
	if h == nil {
		return
	}
	h.once.Do(func() {
		h.mu.Lock()
		if !h.closed && h.stdin != nil {
			b, _ := json.Marshal(map[string]any{"type": "quit"})
			_, _ = h.stdin.Write(append(b, '\n'))
		}
		h.closed = true
		in := h.stdin
		h.stdin = nil
		h.mu.Unlock()
		if in != nil {
			_ = in.Close()
		}
		if h.cmd != nil && h.cmd.Process != nil {
			// 给辅助进程短暂时间自行退出，再强制清理
			done := make(chan struct{})
			go func() { _ = h.cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(350 * time.Millisecond):
				_ = h.cmd.Process.Kill()
				<-done
			}
		}
		if h.script != "" {
			_ = os.Remove(h.script)
		}
	})
}

func (a *rdAgent) helperAvailable() bool {
	a.helperMu.Lock()
	defer a.helperMu.Unlock()
	return a.helper != nil
}

func (a *rdAgent) helperSend(obj map[string]any) {
	a.helperMu.Lock()
	h := a.helper
	a.helperMu.Unlock()
	if h != nil {
		h.send(obj)
	}
}

func (a *rdAgent) helperLoop(h *rdHelper) {
	for ev := range h.events {
		switch ev.Event {
		case "clip_change":
			if a.isClipboardAuto() && a.isControlGranted() {
				a.writeJSON(map[string]any{"type": "clipboard", "action": "change", "text": ev.Text})
			}
		case "clip_data":
			a.writeJSON(map[string]any{"type": "clipboard", "action": "data", "text": ev.Text})
		case "clip_ack":
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": ev.OK, "message": ev.Message})
		case "revoke":
			a.revokeByRemote()
		case "disconnect":
			a.disconnectByRemote()
		}
	}
}

func (a *rdAgent) isClipboardAuto() bool {
	a.helperMu.Lock()
	defer a.helperMu.Unlock()
	return a.clipAuto
}

func (a *rdAgent) setClipboardAuto(on bool) {
	a.helperMu.Lock()
	a.clipAuto = on
	a.helperMu.Unlock()
	a.helperSend(map[string]any{"type": "clip_auto", "enabled": on})
}

func (a *rdAgent) updateTrayState() {
	a.ctlMu.Lock()
	st := a.control
	a.ctlMu.Unlock()
	a.helperSend(map[string]any{"type": "tray_state", "state": st})
}

func (a *rdAgent) handleClipboard(cmd rdInputCmd) {
	switch cmd.Action {
	case "auto":
		a.setClipboardAuto(cmd.Enabled)
		a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": true, "message": "自动同步已" + map[bool]string{true: "开启", false: "关闭"}[cmd.Enabled]})
	case "get":
		if !a.isControlGranted() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "请先获得控制权限再读取远端剪贴板"})
			return
		}
		if !a.helperAvailable() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "被控端缺少剪贴板辅助组件（需要 python3-gi/GTK）"})
			return
		}
		a.helperSend(map[string]any{"type": "clip_get"})
	case "set":
		if !a.isControlGranted() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "请先获得控制权限再写入远端剪贴板"})
			return
		}
		if !a.helperAvailable() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "被控端缺少剪贴板辅助组件（需要 python3-gi/GTK）"})
			return
		}
		if len(cmd.Text) > 256*1024 {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "剪贴板文本超过 256KB 限制"})
			return
		}
		a.helperSend(map[string]any{"type": "clip_set", "text": cmd.Text})
	}
}

func (a *rdAgent) revokeByRemote() {
	a.ctlMu.Lock()
	wasActive := a.control == rdControlGranted || a.control == rdControlPending
	if wasActive {
		a.control = rdControlReadOnly
	}
	a.ctlMu.Unlock()
	a.cancelDialog()
	a.releaseAllInputs()
	if wasActive {
		go rdNotify("SSH 文件侠客", "被控端已通过托盘撤销远程控制")
		a.writeJSON(map[string]any{
			"type":    "control",
			"state":   "released",
			"revoked": true,
			"by":      "remote",
			"message": "被控端已通过托盘撤销远程控制",
		})
	} else {
		a.writeJSON(map[string]any{"type": "notice", "message": "当前没有正在进行的远程控制"})
	}
	a.updateTrayState()
}

func (a *rdAgent) disconnectByRemote() {
	a.writeJSON(map[string]any{"type": "error", "message": "被控端已通过托盘断开远程桌面"})
	a.stop()
	os.Exit(0)
}

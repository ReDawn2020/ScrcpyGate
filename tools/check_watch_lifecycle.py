"""Exercise the embedded Vue UI in Chrome with a disposable Go gateway and simulated devices."""

import argparse
import asyncio
import json
import os
from pathlib import Path
import secrets
import struct
import subprocess
import zipfile

from playwright.sync_api import expect, sync_playwright
from websockets.legacy.server import serve

if __package__:
    from .check_initial_setup import HOST, sandbox
    from .check_redawn_integration import WebUI
else:
    from check_initial_setup import HOST, sandbox
    from check_redawn_integration import WebUI


def check_admin(page, url, endpoint, password):
    """Set the initial password, verify page access and save real settings on mobile."""
    pw = secrets.token_urlsafe(24) + "8aB!"
    page.goto(url + "/login")
    page.locator("#password:enabled").wait_for()
    page.locator("#lang-select").select_option("en-US")
    expect(page.locator("html")).to_have_attribute("lang", "en-US")
    page.locator("#lang-select").select_option("zh-CN")
    page.locator("#theme-select").select_option("dark")
    expect(page.locator("html")).to_have_class("dark")
    page.locator("#theme-select").select_option("light")
    page.locator("#password").fill(pw)
    page.locator("#confirm-password").fill(pw)
    page.locator("#login-submit").click()
    page.wait_for_url("**/mirror*")
    page.locator("h1").first.wait_for()
    # Enrollment and ordinary login use distinct gateway requests.
    page.context.clear_cookies()
    page.goto(url + "/login")
    page.locator("#username:enabled").fill("admin")
    expect(page.locator("#confirm-password")).not_to_be_visible()
    page.locator("#password").fill(pw)
    page.locator("#login-submit").click()
    page.wait_for_url("**/mirror*")
    page.locator("h1").first.wait_for()
    for path in [
        "/admin",
        "/devices",
        "/users",
        "/alas",
        "/push",
        "/security",
        "/logs",
        "/site",
        "/quality",
        "/mirror-admin",
    ]:
        page.goto(url + path)
        page.locator("h1").first.wait_for()
        expect(page.locator("nav a[aria-current=page]").first).to_have_attribute("href", path)
        for width in [1280, 390]:
            page.set_viewport_size({"width": width, "height": 830})
            assert page.evaluate("document.body.scrollWidth<=innerWidth"), (path, width)
    page.set_viewport_size({"width": 390, "height": 844})
    page.goto(url + "/security#network")
    expect(page.locator('select[name="scope"]')).to_have_value("lan")
    expect(page.locator('select[name="http_scope"]')).to_have_value("local")
    page.locator('textarea[name="allowlist"]').fill("127.0.0.1")
    with page.expect_response(lambda r: r.request.method == "PUT" and r.url.endswith("/api/admin/network-access")) as policy:
        page.locator('form:has(select[name="http_scope"])').get_by_role("button", name="保存", exact=True).click()
    assert policy.value.ok and policy.value.json()["allowlist"] == ["127.0.0.1"], policy.value.text()
    assert page.evaluate("document.body.scrollWidth<=innerWidth")
    for path, action in [("/devices", "新增设备"), ("/users", "添加用户"), ("/alas", "连接设置")]:
        page.goto(url + path)
        if path == "/alas":
            setup = page.locator("dialog[open]")
            setup.locator("input[type=url]").fill(endpoint)
            setup.locator("input[type=password]").fill(password)
            with page.expect_response(lambda r: r.request.method == "POST" and r.url == url + "/api/admin/alas/setup") as saved:
                setup.get_by_role("button", name="连接并启用", exact=True).click()
            assert saved.value.ok and password not in saved.value.text()
            expect(setup).not_to_be_visible()
        page.get_by_role("button", name=action, exact=True).click()
        box = page.locator("dialog[open]").first
        b = box.get_by_role("button", name="保存", exact=True)
        bg = b.evaluate("(b)=>getComputedStyle(b).backgroundColor")
        assert bg != "rgba(0, 0, 0, 0)", path
        if path == "/alas":
            expect(box.locator("input[type=url]")).to_have_value(endpoint)
            expect(box.locator("input[type=password]")).to_have_value("")
        if path == "/devices":
            box.locator("input[type=text],input:not([type])").nth(0).fill("Test screen")
            box.locator("input[type=text],input:not([type])").nth(1).fill("127.0.0.1:59391")
        if path == "/users":
            box.locator("input[autocomplete=username]").fill("operator")
            box.locator("input[type=password]").first.fill(secrets.token_urlsafe(22) + "3aA!")
            box.get_by_role("checkbox", name="永久有效").check()
        with page.expect_response(lambda r: r.request.method in ("PUT", "POST") and "/api/admin/" in r.url) as res:
            b.click()
        assert res.value.ok, (path, res.value.status)
        expect(box).not_to_be_visible()
    page.goto(url + "/logs")
    page.get_by_text("日志维护", exact=True).first.click()
    for button, scope in [("导出运行日志", "runtime"), ("导出完整日志", "all_retained_logs")]:
        with page.expect_download() as download:
            page.get_by_role("button", name=button, exact=True).click()
        with zipfile.ZipFile(download.value.path()) as archive:
            assert [
                json.loads(archive.read(name))["scope"] for name in archive.namelist() if name.endswith("manifest.json")
            ] == [scope]
    print("Setup, admin routes, mobile forms and exports OK")


def cast_setup(page, url):
    """Keep the real session, workbench settings and ReDawn proxy; simulate Android devices."""
    video, control, messages = [], [], []
    devices = [
        {
            "id": "test" + str(i),
            "name": f"Android {i}",
            "model": "Pixel 7",
            "state": "device",
            "can_view": True,
            "can_control": True,
            "online": True,
            "enabled": True,
        }
        for i in range(1, 4)
    ]

    def snapshot(route):
        """Expose the test devices on the real workspace."""
        data = route.fetch().json()
        assert data["workbench_alas_visible"] and data["alas_enabled"]
        data["devices"] = devices
        route.fulfill(json=data)

    page.route("**/api/workbench/snapshot*", snapshot)
    page.route("**/mirror/start*", lambda r: r.fulfill(json={"ok": True, "viewer_token": "local"}))
    page.route("**/mirror/stop-self*", lambda r: r.fulfill(json={"ok": True}))

    def mock_socket(ws):
        """Respond to video heartbeats and grant per-device leases."""
        is_video = "/video?" in ws.url
        (video if is_video else control).append(ws)

        def handle(msg):
            """Keep binary input tagged by destination to check synchronized controls."""
            if isinstance(msg, bytes):
                messages.append((ws.url, msg))
                return
            data = json.loads(msg)
            messages.append(data)
            if isinstance(data, dict):
                if data["type"] in ("acquire_control", "takeover_control"):
                    ws.send(json.dumps({"type": "control_lock", "ok": True, "owner": "admin"}))
                if data["type"] == "video_ping":
                    ws.send(json.dumps({"type": "video_pong", "token": data["token"]}))
                if data["type"] == "video_cadence":
                    ws.send(json.dumps({"type": "video_cadence", "token": data["token"], "sample": {"gatewayFrames": 37}}))

        ws.on_message(handle)
        if is_video:
            ws.send(
                json.dumps(
                    {
                        "type": "hello",
                        "client_id": "sim",
                        "video_transport": "raw-v2",
                        "video_codec": "h264",
                        "rtc": False,
                        "policy": {"viewer_idle_minutes": 5},
                    }
                )
            )

    page.route_web_socket("**/ws/devices/**", mock_socket)
    page.goto(url + "/mirror?device=test1")
    page.wait_for_selector("video", timeout=6000)
    page.locator('[data-action="watch"]').first.click()
    await_count(page, video, 1)
    return video, control, messages


def h264():
    """Produce one real baseline H.264 IDR including its configuration."""
    return subprocess.check_output(
        [
            "ffmpeg",
            "-loglevel",
            "error",
            "-f",
            "lavfi",
            "-i",
            "testsrc2=size=320x180:rate=30",
            "-frames:v",
            "1",
            "-c:v",
            "libx264",
            "-tune",
            "zerolatency",
            "-profile:v",
            "baseline",
            "-pix_fmt",
            "yuv420p",
            "-f",
            "h264",
            "-",
        ]
    )


def packet(frame, i):
    """Wrap a keyframe in the gateway's Raw v2 wire header."""
    return struct.pack(">4sBBHIIQHHI", b"SGV2", 1, 3, 32, i, 1, 1000000 + i * 33333, 320, 180, len(frame)) + frame


def wait_frame(page, width):
    """Check a decoded frame instead of assuming playback after signaling."""
    for _ in range(120):
        if page.locator(".screen [aria-label]").first.evaluate(
            """(v,width)=> v instanceof HTMLCanvasElement
                ? v.width===width && v.getContext('2d').getImageData(0,0,width,v.height).data.some((x,i)=>i%4!==3 && x>64)
                : v.videoWidth===width && v.readyState>=2""", width
        ):
            return
        page.wait_for_timeout(50)
    raise AssertionError(f"No decoded {width} frame")


def webrtc(page, video, messages, frame, direct=False):
    """Negotiate with a browser peer and check current and stale fallback messages."""
    v = video[0]

    def wait_message(name):
        """Allow the real ICE and encoder callbacks to run."""
        for _ in range(200):
            for msg in messages:
                if isinstance(msg, dict) and msg.get("type") == name:
                    return msg
            page.wait_for_timeout(50)
        if window_stats := page.evaluate("""async () => {
            if (!window.testPeer) return
            const report=await window.testPeer.getStats()
            const tx=[...report.values()].find(s=>s.type==='outbound-rtp' && s.kind==='video')
            return {sent:tx?.framesSent,keys:tx?.keyFramesEncoded,pli:tx?.pliCount,
                codec:report.get(tx?.codecId)?.mimeType, transform:typeof RTCRtpScriptTransform,
                player:document.querySelector('[data-action=diagnostics]')?.textContent}
        }"""):
            print("WebRTC test peer", page.context.browser.version, window_stats)
        raise AssertionError(
            [msg.get("type") + str(msg.get("reason", "")) for msg in messages if isinstance(msg, dict)]
        )

    v.send(json.dumps({"type": "rtc_ready", "rtc_epoch": 3}))
    offer = wait_message("rtc_offer")
    assert offer["rtc_epoch"] == 3
    answer = page.evaluate(
        """async sdp=>{
        const peer=window.testPeer=new RTCPeerConnection({iceServers:[]})
        const canvas=document.createElement('canvas')
        canvas.width=640
        canvas.height=360
        const ctx=canvas.getContext('2d')
        const stream=canvas.captureStream(0)
        const track=stream.getVideoTracks()[0]
        window.drawFrame=()=>{
            ctx.fillStyle='green'
            ctx.fillRect(0,0,640,360)
            ctx.fillStyle='white'
            ctx.fillRect((Date.now()/5)%300,40,60,60)
            track.requestFrame()
        }
        peer.addTrack(track,stream)
        await peer.setRemoteDescription({type:'offer',sdp})
        await peer.setLocalDescription(await peer.createAnswer())
        if(peer.iceGatheringState!=='complete')await new Promise(resolve=>{
            peer.onicegatheringstatechange=()=>{if(peer.iceGatheringState==='complete')resolve()}
            setTimeout(resolve,1500)
        })
        return peer.localDescription.sdp
    }""",
        offer["sdp"],
    )
    v.send(json.dumps({"type": "rtc_answer", "sdp": answer, "rtc_epoch": 3, "restart": False}))
    # Mirror the gateway's startup order. Start publishing once the receiver signals readiness.
    wait_message("rtc_connected")
    page.evaluate("window.drawFrame(); window.draw=setInterval(window.drawFrame,40)")
    wait_message("rtc_playing")
    wait_frame(page, 640)
    active = page.locator(".screen [aria-label]").first
    assert active.evaluate("v=>v.tagName") == ("CANVAS" if direct else "VIDEO")
    if direct:
        page.locator("[data-action=diagnostics]").first.click()
        expect(page.locator("dialog[open]")).to_contain_text("webrtc · webcodecs")
        wait_message("video_cadence")
        expect(page.locator("dialog[open]")).to_contain_text("37 fps")
        page.keyboard.press("Escape")
    print("WebRTC rendered", "WebCodecs" if direct else "native")
    v.send(json.dumps({"type": "rtc_ready", "rtc_epoch": 2}))
    v.send(json.dumps({"type": "rtc_fallback", "rtc_epoch": 1}))
    page.wait_for_timeout(80)
    assert active.evaluate("v=>(v.videoWidth||v.width)===640")
    v.send(json.dumps({"type": "rtc_fallback", "rtc_epoch": 3, "reason": "simulated"}))
    page.wait_for_timeout(180)
    v.send(packet(frame, 60))
    wait_frame(page, 320)
    print("WS fallback rendered")
    page.evaluate("clearInterval(window.draw);delete window.drawFrame;window.testPeer.close()")


def await_count(page, items, n):
    """Dispatch Playwright events until the expected number of sockets or messages arrive."""
    for _ in range(100):
        if len(items) >= n:
            return
        page.wait_for_timeout(50)
    raise AssertionError(f"Expected {n} events, received {len(items)}")


def check_webcodecs(page, url):
    """Verify WebCodecs, RTC and lazy MSE fallback on one controlled session."""
    page.add_init_script("localStorage.setItem('scrcpygate-rtc-webcodecs','1')")
    requests = []
    page.on("request", lambda r: requests.append(r.url))
    video, control, messages = cast_setup(page, url)

    def check_touch(surface):
        """Check that a single click reaches the original device exactly once."""
        start = len(messages)
        surface.click()
        page.wait_for_timeout(100)
        touches = [m[1] for m in messages[start:] if isinstance(m, tuple) and m[1][0] == 2]
        assert [m[1] for m in touches] == [0, 1]
        assert struct.unpack_from(">HH", touches[0], 18) == (320, 180)

    frame = h264()
    video[0].send(packet(frame, 1))
    wait_frame(page, 320)
    canvas = page.locator(".screen canvas[aria-label]")
    expect(canvas).to_be_visible()
    page.locator("[data-action=acquire]").first.click()
    await_count(page, control, 1)
    expect(page.locator(".tile.owned")).to_have_count(1)
    check_touch(canvas)
    webrtc(page, video, messages, frame, direct=True)
    page.evaluate("localStorage.removeItem('scrcpygate-rtc-webcodecs')")
    expect(canvas).to_be_visible()
    assert not any("jmuxer" in path.lower() for path in requests)

    # Skip one sequence to rebuild the decoder, then reject both probes.
    page.evaluate("""() => {
        window.probes = []
        VideoDecoder.isConfigSupported = async config => {
            window.probes.push(config.hardwareAcceleration)
            return {supported: false, config}
        }
    }""")
    video[0].send(packet(frame, 62))
    screen = page.locator(".screen video[aria-label]")
    expect(screen).to_be_visible()
    wait_frame(page, 320)
    assert page.evaluate("window.probes") == ["no-preference", "prefer-software"]
    assert sum("jmuxer" in path.lower() for path in requests) == 1
    check_touch(screen)
    assert len(video) == len(control) == 1
    assert sum(isinstance(m, dict) and m.get("type") == "acquire_control" for m in messages) == 1
    print("Automatic WebCodecs, RTC and MSE fallback with touch OK")


def check_mirror(page, url):
    """Exercise the compatibility override, linked views and input on a two-device preview."""
    page.add_init_script("sessionStorage.setItem('sg.webcodecs','0')")
    page.set_viewport_size({"width": 1440, "height": 900})
    frame = h264()
    video, control, messages = cast_setup(page, url)
    video[0].send(packet(frame, 1))
    wait_frame(page, 320)
    webrtc(page, video, messages, frame)
    direction = page.locator(".bar .direction")
    for mode in ("portrait", "landscape"):
        direction.select_option(mode)
        page.wait_for_function("""portrait => {
            const video = document.querySelector('video[aria-label]');
            const box = video.parentElement.getBoundingClientRect();
            const ratio = video.videoWidth / video.videoHeight;
            return Math.abs(box.width / box.height - (portrait ? 1 / ratio : ratio)) < 0.01;
        }""", arg=mode == "portrait")
    # Use the real touch path on list grips and pane separators.
    cdp = page.context.new_cdp_session(page)

    def drag(handle, dx=0, dy=0):
        """Keep the gesture alive past the edge of its handle."""
        handle.tap(trial=True)
        rect = handle.bounding_box()
        x, y = rect["x"] + rect["width"] / 2, rect["y"] + rect["height"] / 2
        for event, points in [
            ("touchStart", [{"x": x, "y": y}]),
            ("touchMove", [{"x": x + dx, "y": y + dy}]),
            ("touchEnd", []),
        ]:
            cdp.send("Input.dispatchTouchEvent", {"type": event, "touchPoints": points})

    grips = page.locator("li:has([data-config]) .handle")
    expect(grips).to_have_count(2)
    order = page.locator("[data-config] strong").all_text_contents()
    assert sorted(order) == ["alpha", "beta"]
    drag(grips.first, dy=grips.last.bounding_box()["y"] - grips.first.bounding_box()["y"])
    expect(page.locator("[data-config] strong")).to_have_text(list(reversed(order)))
    page.locator('[data-config="alpha"]').click()
    shell = page.frame_locator("#alas-inline-frame")
    native = shell.frame_locator('iframe[src*="config=alpha"]').locator("body#app")
    # The native fixture has no editor. A DOM marker detects an unwanted reload
    # just as an unsaved edit would, even when the iframe URL stays the same.
    expect(native).to_be_attached()
    # The native bridge consumes and deletes its bootstrap scope before rendering.
    assert native.evaluate("el => el.ownerDocument.location.hash") == "#/i/alpha/overview"
    native.evaluate("el => el.dataset.draft = 'unsaved'")
    tools = page.locator(".bar .alas-tools")
    expect(tools.locator("#alas-actions button")).to_be_visible()
    link = tools.locator("a")
    expect(link).to_have_attribute("target", "_blank")
    assert "standalone=1" in link.get_attribute("href")
    scale = tools.locator("input")
    area = page.locator(".edit-area")
    fixed = area.bounding_box()
    for _ in range(4):
        scale.press("ArrowLeft")
    expect(scale).to_have_value("80")
    assert area.bounding_box() == fixed
    alas_frame = page.locator("#alas-inline-frame")
    assert alas_frame.evaluate("el => Math.abs(el.clientWidth * 0.8 - el.parentElement.clientWidth) < 1")
    assert abs(alas_frame.bounding_box()["width"] - fixed["width"] + 2) < 1
    expect(native).to_have_attribute("data-draft", "unsaved")
    with page.expect_popup() as opened:
        link.click()
    popup = opened.value
    expect(popup.locator("body#app")).to_be_attached()
    assert popup.evaluate("location.hash") == "#/i/alpha/overview"
    popup.close()
    expect(native).to_have_attribute("data-draft", "unsaved")
    split = page.locator('[data-layout="split"]')
    expect(split).to_have_attribute("aria-pressed", "false")
    expect(page.locator(".workspace")).to_be_hidden()
    split.click()
    expect(native).to_have_attribute("data-draft", "unsaved")
    divider = page.get_by_role("separator").last
    before = divider.get_attribute("aria-valuenow")
    divider.press("ArrowRight")
    expect(divider).not_to_have_attribute("aria-valuenow", before)
    divider.dblclick()
    expect(divider).to_have_attribute("aria-valuenow", before)
    pane = page.locator(".workspace")
    width = pane.bounding_box()["width"]
    drag(divider, dx=72)
    assert pane.bounding_box()["width"] > width
    page.set_viewport_size({"width": 390, "height": 844})
    expect(divider).to_have_attribute("aria-orientation", "horizontal")
    tools.locator(".toggle").click()
    expect(scale).to_have_value("80")
    rotate = tools.locator(".rotate")
    expect(rotate).to_be_visible()
    rotate.click()
    expect(rotate).to_have_attribute("aria-pressed", "true")
    assert page.locator(".edit-area").evaluate('''el => {
        const frame = el.querySelector('.edit-content')
        return Math.abs(frame.offsetWidth - el.clientHeight) <= 1 &&
          Math.abs(frame.offsetHeight - el.clientWidth) <= 1 &&
          Math.abs(frame.getBoundingClientRect().left - el.getBoundingClientRect().left) <= 2
    }''')
    expect(native).to_have_attribute("data-draft", "unsaved")
    rotate.click()
    expect(rotate).to_have_attribute("aria-pressed", "false")
    tools.locator(".reset").click()
    expect(scale).to_have_value("100")
    page.keyboard.press("Escape")
    height = pane.bounding_box()["height"]
    drag(divider, dy=52)
    assert pane.bounding_box()["height"] > height
    expect(native).to_have_attribute("data-draft", "unsaved")
    page.set_viewport_size({"width": 1440, "height": 900})
    expect(divider).to_have_attribute("aria-orientation", "vertical")
    with page.expect_response("**/alas/embed/proxy/*config=beta*") as switched:
        page.locator('[data-config="beta"]').click()
    assert switched.value.ok
    native = shell.frame_locator('iframe[src*="config=beta"]').locator("body#app")
    expect(native).to_be_attached()
    assert native.evaluate("el => el.ownerDocument.location.hash") == "#/i/beta/overview"
    with page.expect_response("**/alas/embed/proxy/*config=beta*"):
        tools.locator("#alas-actions button").click()
    expect(native).to_be_attached()
    assert len(video) == 1
    page.locator('[data-device="test2"]').click()
    await_count(page, video, 3)
    expect(page.locator("video")).to_have_count(2)
    for v in video[1:]:
        v.send(packet(frame, 1))
    # A manual split belongs to the user, even when a preview changes size.
    native.evaluate("el => el.dataset.draft = 'pending'")
    fit = page.locator("[data-grid=fit]")
    divider.press("Home")
    assert pane.bounding_box()["width"] < page.locator(".panes").bounding_box()["width"] * 0.28
    page.locator(".bar .direction").select_option("landscape")
    divider.press("Home")
    page.wait_for_function("document.querySelector('.tile').offsetWidth > 240")
    minimum = pane.bounding_box()["width"]
    drag(divider, dx=-120)
    assert pane.bounding_box()["width"] == minimum
    drag(divider, dx=1440)
    expect(page.locator(".edit-area")).to_be_hidden()
    drag(divider, dx=-400)
    expect(page.locator(".edit-area")).to_be_visible()
    expect(native).to_have_attribute("data-draft", "pending")
    divider.press("Home")
    assert pane.locator(".tile header").first.evaluate("""header =>
        header.scrollWidth <= header.clientWidth && header.querySelector('strong').offsetWidth > 0
    """)
    zoom = page.locator(".bar .zoom")
    zoom.press("End")
    expect(zoom).to_have_value("150")
    zoom.press("Home")
    expect(zoom).to_have_value("20")
    zoom.press("ArrowRight")
    expect(zoom).to_have_value("25")
    drag(divider, dx=354 - pane.bounding_box()["width"])
    page.wait_for_function("document.querySelector('.tile').offsetWidth === 330")
    tiles = pane.locator(".tile")
    assert tiles.first.bounding_box()["x"] == tiles.last.bounding_box()["x"] == pane.bounding_box()["x"] + 12
    assert tiles.first.evaluate('''tile => {
        const header = tile.querySelector('header')
        const chrome = matchMedia('(pointer: coarse)').matches ? 51 : 43
        return header.querySelector('[data-action="watch"]') && header.querySelector('[data-action="open"]')
            && tile.offsetHeight - tile.querySelector('.stage').offsetHeight === chrome
    }''')
    drag(divider, dx=286)
    fixed = pane.bounding_box()["width"]
    assert fixed == 640
    editor = page.locator(".edit-area")
    editor_box = editor.bounding_box()
    for pressed in ("true", "false"):
        fit.click()
        expect(fit).to_have_attribute("aria-pressed", pressed)
        assert pane.bounding_box()["width"] == fixed
        assert editor.bounding_box() == editor_box
        assert page.locator(".tile").first.bounding_box()["width"] == fixed - 24
    expect(zoom).to_have_value("25")
    drag(divider, dx=56)
    # Linked workspaces stay in a single column even when two cards could fit.
    assert tiles.first.bounding_box()["x"] == tiles.last.bounding_box()["x"]
    assert tiles.first.bounding_box()["y"] < tiles.last.bounding_box()["y"]
    headers = page.locator('[data-grid="headers"]')
    headers.click()
    expect(tiles.locator('header')).to_have_count(0)
    assert tiles.first.evaluate("el => el.offsetHeight === el.querySelector('.stage').offsetHeight + 2")
    headers.click()
    expect(tiles.locator('header')).to_have_count(2)
    zoom.evaluate("""el => { el.value = '40'; el.dispatchEvent(new Event('input', { bubbles: true })); }""")
    expect(native).to_have_attribute("data-draft", "pending")
    divider.dblclick()
    page.locator("[data-grid=control]").click()
    sync = page.locator("[data-grid=sync]")
    buttons = page.locator("[data-action=acquire]")
    buttons.first.click()
    expect(page.locator(".control-dot")).to_have_count(1)
    expect(sync).to_be_disabled()
    buttons.last.click()
    sync.click()
    expect(sync).to_have_attribute("aria-pressed", "true")
    expect(sync).to_have_text("同步 2 台")
    expect(page.locator(".tile.synced .control-dot")).to_have_text(["同步中", "同步中"])
    offset = len(messages)
    page.locator("video").first.click()
    await_count(page, messages, offset + 4)
    targets = {item[0] for item in messages[offset:] if isinstance(item, tuple)}
    assert targets == {c.url for c in control} and len(targets) == 2, targets
    tiles.first.locator("header [data-action=more]").click()
    tiles.first.locator("[data-action=text_input]").click()
    dialog = tiles.first.locator("dialog[open]")
    expect(dialog).to_contain_text("Android 2")
    dialog.locator("textarea").fill("测试文本")
    dialog.locator("[data-text=save]").click()
    dialog.locator("textarea").fill("")
    dialog.locator("[data-text=reuse]").click()
    dialog.locator("[data-text=remove]").click()
    offset = len(messages)
    dialog.locator("button[type=submit]").click()
    for _ in range(50):
        sent = [item for item in messages[offset:] if isinstance(item, tuple) and item[1][0] == 9]
        if len(sent) >= 2:
            break
        page.wait_for_timeout(30)
    assert len(sent) == 2 and {dest for dest, _ in sent} == targets
    assert all(data[14:].decode() == "测试文本" for _, data in sent)
    page.set_viewport_size({"width": 390, "height": 844})
    expect(page.locator("[data-grid=layout]")).to_be_visible()
    expect(page.locator("[data-grid=fit]")).to_be_hidden()
    for width in (320, 375, 390):
        page.set_viewport_size({"width": width, "height": 844})
        page.locator("[data-grid=layout]").click()
        expect(page.locator("[data-grid=fit]")).to_be_visible()
        assert page.locator("#preview-layout").evaluate("el => el.scrollWidth <= el.clientWidth")
        page.keyboard.press("Escape")
        expect(page.locator("[data-grid=fit]")).to_be_hidden()
        tools.locator(".toggle").click()
        expect(scale).to_be_visible()
        assert tools.locator("#alas-controls").evaluate("el => el.scrollWidth <= el.clientWidth")
        page.keyboard.press("Escape")
        assert tiles.evaluate_all('''items => items.length === 2 && items.every(tile => {
            const header = tile.querySelector('header')
            return header.scrollWidth <= header.clientWidth && header.querySelector('strong').offsetWidth > 0
                && tile.offsetHeight - tile.querySelector('.stage').offsetHeight === 51
        })''')
        assert page.locator(".grid-tools").evaluate("(row)=>row.scrollWidth<=row.clientWidth")
        assert page.locator(".bar").evaluate("(bar)=>bar.clientHeight < 60 && bar.scrollWidth <= bar.clientWidth")
    control[1].send(json.dumps({"type": "control_released"}))
    expect(sync).to_be_disabled()
    expect(sync).to_have_attribute("aria-pressed", "false")
    expect(page.locator(".tile.synced")).to_have_count(0)
    page.get_by_role("button", name="展开设备列表").click()
    sidebar = page.locator(".sidebar.opened")
    expiry = sidebar.locator(".expiry")
    expect(expiry).to_be_visible()
    assert expiry.bounding_box()["y"] == sidebar.locator("summary").bounding_box()["y"]
    assert sidebar.evaluate("el => el.scrollWidth <= el.clientWidth")
    expect(sidebar.locator('[data-device="test1"]')).to_be_visible()
    for count in (3, 2):
        sidebar.locator('[data-device="test3"]').click()
        expect(sidebar.get_by_text(f"已选 {count} 台")).to_be_visible()
    sidebar.get_by_role("button", name="完成").click()
    expect(page.locator(".sidebar")).to_be_hidden()
    assert page.evaluate("document.body.scrollWidth<=innerWidth")
    page.set_viewport_size({"width": 1440, "height": 900})
    page.locator('[data-layout="grid"]').click()
    expect(fit).to_have_attribute("aria-pressed", "false")
    expect(page.locator(".zoom")).to_have_value("40")
    tiles = page.locator(".tiles .tile")
    expect(tiles).to_have_count(3)  # Two playing devices and one idle slot.
    page.wait_for_function("document.querySelector('.tile').offsetWidth === 522")
    before = tiles.first.bounding_box()
    assert before["x"] == pane.bounding_box()["x"] + 12
    assert before["y"] == page.locator(".bar").bounding_box()["height"] + 12
    assert tiles.nth(1).bounding_box()["x"] - before["x"] == 534
    assert tiles.last.bounding_box()["y"] - before["y"] == before["height"] + 12
    playing = page.locator(".tiles .tile.playing")
    expect(playing).to_have_count(2)
    expect(tiles.last.locator('header [data-action="watch"]')).to_have_attribute("aria-label", "开始预览")
    expect(tiles.last.locator('header [data-action="open"]')).to_be_visible()
    playing.first.locator('header [data-action="watch"]').click()
    expect(playing).to_have_count(1)
    assert tiles.first.bounding_box() == before
    fit.click()
    expect(fit).to_have_attribute("aria-pressed", "true")

    def fitted_boxes():
        """The fitted group stays centered inside the padded workspace, even with empty cells."""
        area = pane.locator(".tiles").bounding_box()
        boxes = [tile.bounding_box() for tile in tiles.all()]
        for axis, size in (("x", "width"), ("y", "height")):
            start = min(box[axis] for box in boxes) - area[axis]
            end = area[axis] + area[size] - max(box[axis] + box[size] for box in boxes)
            assert min(start, end) >= -0.5 and abs(start - end) < 1, (area, boxes)
        return boxes

    first, second, last = fitted_boxes()
    assert first["width"] == second["width"] == last["width"]
    assert first["y"] == second["y"] and first["x"] == last["x"]
    assert last["y"] >= first["y"] + first["height"]
    page.locator('[data-grid="arrangement"]').select_option("focus")
    expect(page.locator('[data-grid="featured"]')).to_be_visible()
    top, left, right = fitted_boxes()
    assert left["y"] == right["y"] and left["y"] >= top["y"] + top["height"]
    assert left["width"] == right["width"] and left["x"] + left["width"] <= right["x"]
    assert abs(top["x"] - left["x"]) < 1
    assert abs(top["x"] + top["width"] - right["x"] - right["width"]) < 1
    fit.click()
    assert tiles.first.bounding_box() == before
    # Mobile selection stays separate from the desktop console, and restores without control.
    page.set_viewport_size({"width": 390, "height": 844})
    page.reload()
    expect(page.locator(".workspace.split .tile")).to_have_count(2)
    strip = page.locator(".tiles.carousel")
    expect(strip).to_be_visible()
    assert strip.evaluate("el => el.scrollWidth > el.clientWidth && el.scrollHeight <= el.clientHeight")
    page.locator(".bar .direction").select_option("landscape")
    divider.press("Home")
    phone_min = pane.bounding_box()["height"]
    assert 265 <= phone_min <= 270
    drag(divider, dy=-140)
    assert pane.bounding_box()["height"] == phone_min
    headers.click()
    divider.press("Home")
    assert pane.bounding_box()["height"] == phone_min - 45
    headers.click()
    assert pane.bounding_box()["height"] == phone_min
    drag(divider, dy=115)
    assert pane.bounding_box()["height"] > phone_min + 100
    drag(divider, dy=850)
    expect(page.locator(".edit-area")).to_be_hidden()
    drag(divider, dy=-210)
    expect(page.locator(".edit-area")).to_be_visible()
    divider.press("Home")
    drag(strip, dx=-235)
    page.wait_for_function("document.querySelector('.carousel').scrollLeft > 200")
    expect(page.locator(".tile.playing, .tile.synced, .tile.owned")).to_have_count(0)
    expect(page.locator('[data-grid="control"]')).to_have_attribute("aria-pressed", "false")
    print("Linked views and synchronized controls OK")


def run_browser(url, endpoint, password, browser_options):
    """Keep sync Playwright off the fixture's asyncio event loop."""
    with sync_playwright() as play:
        browser = play.chromium.launch(
            **browser_options,
            args=[
                "--allow-loopback-in-peer-connection",
                "--disable-features=WebRtcHideLocalIpsWithMdns",
                "--use-fake-device-for-media-stream",
                "--use-fake-ui-for-media-stream",
            ],
        )
        try:
            context = browser.new_context(locale="zh-CN", has_touch=True)
            page = context.new_page()
            page.set_default_timeout(10000)
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            check_admin(page, url, endpoint, password)
            native = context.new_page()
            native.set_default_timeout(10000)
            native.on("pageerror", lambda e: errors.append(str(e)))
            check_webcodecs(native, url)
            native.close()
            check_mirror(page, url)
            page.close()
            assert not errors, errors
        finally:
            browser.close()


async def check(binary, browser_options):
    ui = WebUI()
    async with serve(ui.websocket, HOST, 0, process_request=ui.http, close_timeout=2) as webui:
        endpoint = f"http://{HOST}:{webui.sockets[0].getsockname()[1]}"
        async with sandbox(binary, initial_setup=True, trust_proxy=False) as (client, data):
            await asyncio.to_thread(run_browser, str(client.base_url).rstrip("/"), endpoint, ui.password, browser_options)
            assert ui.health_checks and not (data / "admin_setup_code.txt").exists()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", "--go", type=Path, required=True)
    browser = parser.add_mutually_exclusive_group()
    browser.add_argument("--channel", help="Playwright browser channel, e.g. chrome for H.264 support")
    browser.add_argument("--executable-path", help="Chrome or Edge executable (default: SG_BROWSER_EXECUTABLE)")
    args = parser.parse_args()
    executable = args.executable_path or os.environ.get("SG_BROWSER_EXECUTABLE")
    options = {"channel": args.channel} if args.channel else {"executable_path": executable}
    asyncio.run(check(args.binary, options))


if __name__ == "__main__":
    main()

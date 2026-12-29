import AppKit
import WebKit

final class FixtureHost: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    private let core = CorePipe()
    private var window: NSWindow!
    private var web: WKWebView!
    private var entry: URL!
    private var ready = false
    private var early: [Packet] = []

    func applicationDidFinishLaunching(_ notification: Notification) {
        signal(SIGPIPE, SIG_IGN)
        NSApp.appearance = NSAppearance(named: .aqua)
        guard let start = Bundle.main.resourceURL?.appendingPathComponent("ui/index.html"),
              FileManager.default.fileExists(atPath: start.path) else {
            fail("Missing WKWebView fixture resources")
            return
        }
        entry = start.standardizedFileURL
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = false
        configuration.userContentController.add(self, name: "fewpeers")
        let frame = NSRect(x: 0, y: 0, width: 1280, height: 820)
        window = NSWindow(contentRect: frame, styleMask: [.titled, .resizable], backing: .buffered, defer: false)
        window.title = "FewPeers WKWebView Checks"
        window.isReleasedWhenClosed = false
        web = WKWebView(frame: frame, configuration: configuration)
        web.navigationDelegate = self
        web.autoresizingMask = [.width, .height]
        window.contentView = web
        window.orderBack(nil)

        core.received = { [weak self] packet in
            guard let self else { return }
            if self.ready { self.deliver(packet) } else { self.early.append(packet) }
        }
        do {
            try core.start()
            web.loadFileURL(entry, allowingReadAccessTo: entry.deletingLastPathComponent())
        } catch {
            fail("Could not start the isolated WKWebView test helper: \(error.localizedDescription)")
        }
    }

    private func fail(_ message: String) {
        FileHandle.standardError.write(Data((message + "\n").utf8))
        NSApp.terminate(nil)
    }

    private func deliver(_ packet: Packet) {
        web.callAsyncJavaScript("window.fewpeersReceive(packet)", arguments: ["packet": packet],
                                in: nil, in: .page, completionHandler: nil)
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame,
              message.frameInfo.request.url?.standardizedFileURL == entry,
              let packet = message.body as? Packet,
              let id = packet["id"] as? String, id.hasPrefix("view-"),
              let method = packet["method"] as? String, packet["params"] is Packet else { return }
        switch method {
        case "snapshot", "models.list", "history.list", "chat.send", "chat.review", "card.save":
            core.send(packet)
        default:
            deliver(["id": id, "error": "Operation unavailable in the WKWebView test fixture."])
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let local = action.targetFrame?.isMainFrame == true && action.request.url?.standardizedFileURL == entry
        decisionHandler(local ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        ready = true
        early.forEach(deliver)
        early.removeAll()
        NativeSmoke.run(webView, window)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        fail("WKWebView fixture renderer exited")
    }

    func applicationWillTerminate(_ notification: Notification) {
        core.finish()
    }
}

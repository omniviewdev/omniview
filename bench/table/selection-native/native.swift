import AppKit
import WebKit

@MainActor
final class Run: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    let url: URL
    var window: NSPanel?

    init(url: URL) { self.url = url }

    func applicationDidFinishLaunching(_ notification: Notification) {
        guard let screen = NSScreen.main, screen.visibleFrame.width >= 1440, screen.visibleFrame.height >= 930 else {
            fail("need a visible native display that fits 1440×900 content")
        }
        let area = screen.visibleFrame
        let panel = NSPanel(
            contentRect: NSRect(x: area.maxX - 1440, y: area.maxY - 930, width: 1440, height: 900),
            styleMask: [.titled, .nonactivatingPanel], backing: .buffered, defer: false
        )
        panel.title = "Omniview Selection Benchmark (isolated)"
        panel.hidesOnDeactivate = false
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.userContentController.add(self, name: "result")
        let view = WKWebView(frame: NSRect(x: 0, y: 0, width: 1440, height: 900), configuration: config)
        view.navigationDelegate = self
        panel.contentView = view
        window = panel
        panel.orderFrontRegardless()
        view.load(URLRequest(url: url))
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) { self.fail("WKWebView timed out") }
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame, let json = message.body as? String else { fail("missing benchmark result") }
        print(json)
        window?.orderOut(nil)
        exit(0)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        fail(error.localizedDescription)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { fail("WKWebView content process terminated") }

    private func fail(_ reason: String) -> Never {
        FileHandle.standardError.write(Data("\(reason)\n".utf8))
        window?.orderOut(nil)
        exit(1)
    }
}

MainActor.assumeIsolated {
    let app = NSApplication.shared
    app.setActivationPolicy(.accessory)
    let run = Run(url: URL(string: CommandLine.arguments[1])!)
    app.delegate = run
    withExtendedLifetime(run) { app.run() }
}

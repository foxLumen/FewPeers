import AppKit

let application = NSApplication.shared
let fixture = FixtureHost()
application.delegate = fixture
application.setActivationPolicy(.accessory)
application.run()

import AppKit
import WebKit

enum NativeSmoke {
    private static func done(_ value: String) {
        FileHandle.standardOutput.write(Data((value + "\n").utf8))
        NSApp.terminate(nil)
    }

    static func run(_ web: WKWebView, _ window: NSWindow) {
        let test = #"""
        const sleep = ms => new Promise(resolve=>setTimeout(resolve,ms));
        async function until(predicate, label) {
          for(let index=0;index<100;index++) { if(predicate())return; await sleep(50); }
          throw new Error(label);
        }
        const get = query => document.querySelector(query);
        const click = query => { const el=get(query);if(!el)throw new Error(query);el.click(); };
        const type = (selector, value) => {
          const area=get(selector);
          Object.getOwnPropertyDescriptor(Object.getPrototypeOf(area), "value").set.call(area,value);
          area.dispatchEvent(new Event("input", {bubbles:true}));
        };
        try {
          await until(()=>get(".place-picks"),"initial view");
          if(!get(".composer textarea"))throw new Error("composer");
          click(".invite-buttons button:first-child");
          await until(()=>document.querySelectorAll(".participant").length===2,"targets");
          type(".composer textarea", "春天的社区活动");
          await until(()=>get(".composer .send:not(:disabled)"),"can send");
          click(".composer .send");
          await until(()=>get(".chat-invite"),"parallel");
          click(".chat-invite");
          await until(()=>get("dialog[open] .primary"),"review dialog");
          click("dialog[open] .primary");
          await until(()=>get(".judge .markdown"),"review complete");
          click(".conversation-tools button");
          await until(()=>get("dialog[open] .primary"),"create card");
          click("dialog[open] .primary");
          await until(()=>!get("dialog"),"close form");
          click(".side-nav>button[aria-label=看板]");
          await until(()=>get(".task-link"),"linked card");
          if(document.documentElement.scrollWidth>innerWidth)throw new Error("overflow");
          return "ready";
        } catch(e) {
          return String(e.message).slice(0,100) + " | state=" + (get(".splash")?"splash":get(".desktop")?"desktop":"none");
        }
        """#
        web.callAsyncJavaScript(test, arguments: [:], in: nil, in: .page) { result in
            switch result {
            case .failure: done("Native host script error")
            case .success(let response):
                guard response as? String == "ready" else {
                    done("Native host failed — " + (response as? String ?? "unknown")); return
                }
                window.setContentSize(NSSize(width: 960, height: 680))
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) {
                    web.callAsyncJavaScript("""
                        const board=document.querySelector(".columns");
                        return Boolean(board && board.querySelector(".task-link") && board.scrollWidth<=board.clientWidth+1);
                        """, arguments: [:], in: nil, in: .page) { check in
                        guard case .success(let value) = check, value as? Bool == true else { done("Narrow window failed");return }
                        web.takeSnapshot(with: nil) { image,_ in
                            guard let image, let data=image.tiffRepresentation, let bitmap=NSBitmapImageRep(data:data),
                                  let png=bitmap.representation(using:.png,properties:[:]),
                                  let path=ProcessInfo.processInfo.environment["FEWPEERS_SNAPSHOT"] else {
                                done("No native snapshot");return
                            }
                            do { try png.write(to:URL(fileURLWithPath:path)) }
                            catch { done("Native snapshot write failed");return }
                            done("Native WKWebView smoke passed")
                        }
                    }
                }
            }
        }
    }
}

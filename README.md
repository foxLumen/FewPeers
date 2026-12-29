# FewPeers

[简体中文](README.zh-CN.md) · [Illustrated guide in Chinese (PDF)](docs/FewPeers-Quickstart.pdf) · [Privacy](PRIVACY.md)

Ask several AI assistants the same question on your Mac. Compare their answers side by side, invite another assistant to check the work, then choose what to pass on.

**0.3.0 source preview** · Chinese interface · Tested on Apple silicon

![Two independent proposals for a community workshop, with their budgets side by side](images/answers.png)

*The screenshots use simulated accounts, model labels, replies and usage data.*

## Try a decision that needs a second opinion

A community group has ¥3,000 to run a workshop for 30 people. One proposal leaves ¥500 for bad weather. Another leaves ¥300 but moves the event indoors.

1. **Compare.** Start with one assistant. Choose **加一位** to add a second. Each receives the same question and materials and answers independently.
2. **Review.** Choose **邀请评审** and ask, “Do the numbers add up? Which venue would you choose if it rains?” Reviewers see the full candidate answers, including generated documents.
3. **Hand off.** Choose **接着做** under the answer or review you like. Edit the text before asking the next assistant to draft a volunteer invitation.
4. **Follow up.** Use **加入看板** to keep the task linked to the conversation. Press **⌘K** to find it again.

| Edit the handoff | Track the work |
| --- | --- |
| ![Handoff editor with the next instruction](images/handoff.png) | ![A project board with four tasks](images/board.png) |

## Build on macOS

Install Xcode Command Line Tools, Go 1.25 or later, Node.js 22.18 or later and npm. The first build downloads dependencies and Electron. Run these commands in the source directory.

```sh
make app
open build/FewPeers.app
```

The app targets macOS 13.3 or later and builds for the current Mac. The local build uses an ad hoc signature and has no Apple notarization. This preview ships as source only.

On the first screen, choose **体验协作示例**. The built-in example uses prepared answers and a review. It requires no account or model request. Adding the example to the board creates a local task.

## Connect an assistant

Open **设置 → 账号** to add a connection, enable it under **Agent**, then choose a model under **模型**.

- FewPeers can call DeepSeek, Zhipu GLM or Gemini APIs with your key. It can also use a supported subscription through a locally signed-in Codex or Antigravity client.
- External assistants include Codex, Antigravity, Cursor, Grok and Pi. You need the corresponding client. Available models and capabilities depend on the client and account.
- Each live answer, review and handoff runs separately. Tools can add requests. Pi uses its own billing configuration. Check your provider’s bill for actual charges.

**Before sharing files**, check each recipient, workspace and permission. Parallel answers and reviews run read-only, which can still allow reading and transmitting data. FewPeers stores conversations and images locally without additional database encryption. See [what leaves your Mac](PRIVACY.md).

## Explore the code

The [React interface](ui/) runs in an [Electron host](electron/). A [Go core](cmd/fewpeers/) coordinates [conversations](internal/workbench/), [built-in tools](internal/agent/) and [external clients](internal/agents/). The [Swift bridge](desktop/) handles macOS integration.

Run `make test` from a graphical Mac session with Python 3 and Google Chrome. To use Playwright Chromium instead, run `make ui` and `npx playwright install chromium` first. For Go tests and static checks alone, use `make core-test`.

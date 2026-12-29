# FewPeers

[简体中文](README.zh-CN.md) · [Illustrated guide in Chinese (PDF)](docs/FewPeers-Quickstart.pdf) · [Privacy](PRIVACY.md)

**Get independent ideas from several AI assistants without explaining the project over and over.**

FewPeers is a personal AI workspace for Mac. When you’re planning an event, researching a topic or weighing a technical decision on your own, it helps to have a second opinion. Give your assistants the same brief, compare their proposals and turn the ideas you choose into the next draft.

- **See what each assistant noticed.** They answer independently, without seeing each other’s replies. Compare the results side by side to spot different assumptions and overlooked options.
- **Check what matters to you.** Ask another assistant to test the proposals against your original materials and your own criteria. You can also get a critique of a single draft.
- **Pick up where you left off.** Edit the parts you want to keep and pass them to the next assistant. Link the task to its conversation so you can find the reasoning behind a decision days later.

You can use supported subscriptions, local clients or APIs. You decide which ideas to take forward.

![Two independent proposals for a community workshop, with their budgets side by side](images/answers.png)

*The screenshots use simulated accounts, model labels, replies and usage data.*

## Is a rainproof venue worth another ¥200?

You have ¥3,000 for a weekend workshop for 30 people. In the screenshot, a garden fair costs ¥2,500, leaving ¥500 in reserve. A workshop at the library costs ¥2,700, includes an instructor and can go ahead in the rain.

The garden looks like the better deal. Ask a reviewer whether ¥500 would cover a last-minute change of venue, and you have a specific question for the venue manager. If keeping the date matters most, you could choose the library, borrow the craft swap from the garden plan and have another assistant draft a volunteer invitation around that decision.

## Try it with a sample, then bring your own question

**Version 0.3.0 is a source preview with a Chinese interface, tested on Apple silicon.** Build the app on your Mac using the instructions below. On first launch, choose **体验协作示例**. The example contains two prepared answers and a review. Its budget figures differ from the screenshot above. It requires no account or model calls. Choose **加入看板**, then **创建任务** to save the sample task locally.

Once you’ve connected your assistants, try the same process with your own materials.

1. **Compare options.** Choose one assistant, then **加一位** to add another. Send your question and materials once. Each assistant follows its own thread when you ask a follow-up.
2. **Check the details.** Choose **邀请评审** and specify what to check. Reviewers receive the original question, materials and full candidate answers, including generated documents.
3. **Build on a decision.** Choose **接着做** under an answer or review. Edit the handoff, add the next instruction and start a new conversation.
4. **Follow up.** Choose **加入看板**, enter a task title and select **创建任务** to link the task to the conversation. Press **⌘K** to find the conversation again.

| Edit the handoff | Track the work |
| --- | --- |
| ![Handoff editor with the next instruction](images/handoff.png) | ![A project board with four tasks](images/board.png) |

## Connect an assistant

Open **设置 → 账号** to add a connection, enable it under **Agent**, then choose a model under **模型**.

- FewPeers can call DeepSeek, Zhipu GLM or Gemini APIs with your key. It can also use a supported subscription through a locally signed-in Codex or Antigravity client.
- External assistants include Codex, Antigravity, Cursor, Grok and Pi. You need the corresponding client. Available models and capabilities depend on the client and account.
- Each live answer, review and handoff runs separately. Tools can add requests. Pi uses its own billing configuration. Check your provider’s bill for actual charges.

**Before sharing files**, check each recipient, workspace and permission. Parallel answers and reviews run read-only, which can still allow reading and transmitting data. FewPeers stores conversations and images locally without additional database encryption. See [what leaves your Mac](PRIVACY.md).

## Build on macOS

Install Xcode Command Line Tools, Go 1.25 or later, Node.js 22.18 or later and npm. The first build downloads dependencies and Electron. Run these commands in the source directory.

```sh
make app
open build/FewPeers.app
```

The app targets macOS 13.3 or later and builds for the current Mac. The local build uses an ad hoc signature and has no Apple notarization. This preview ships as source only.

## Follow a question through the code

1. **How do the answers stay independent?** The [composer](ui/composer.tsx) collects the question and participants. The [workbench service](internal/workbench/service.go) schedules a job for each assistant. In [the request builder](internal/workbench/context.go), `buildRequest` assembles each assistant’s own conversation history.
2. **What does a reviewer see?** Follow `prepareReviews` in the [review scheduler](internal/workbench/review.go) to [`buildReview`](internal/workbench/context.go) to see how the question, materials and complete answers form a separate request.
3. **What carries over to a new conversation?** [`TransferDialog`](ui/collaboration.tsx) lets you preview and edit the handoff. The [handoff tests](tests/chat-view.mjs) show how passing a selected exchange differs from including the full conversation.

Run `make test` from a graphical Mac session with Python 3 and Google Chrome. To use Playwright Chromium instead, run `make ui` and `npx playwright install chromium` first. For Go tests and static checks alone, use `make core-test`.

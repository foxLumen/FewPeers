# FewPeers

**English** · [简体中文](README.zh-CN.md)

FewPeers is a **personal workspace for collaborating with multiple AI assistants**. Assistants such as Codex, Antigravity and Cursor can take on different roles in the same project, from research and drafting to independent review and execution.

Several assistants can work from the same brief and source material in parallel. FewPeers displays their proposals side by side and keeps follow-up discussions separate. A reviewer can check a single draft against the sources or compare the assumptions behind competing proposals.

A handoff starts a new conversation with selected passages from a proposal or review. The text is editable, and a link leads back to the original discussion. The project board tracks related tasks alongside the decisions behind them.

[Illustrated guide in Chinese (PDF)](docs/FewPeers-Quickstart.pdf) · [Privacy and data handling](PRIVACY.md)

## Comparing proposals

A community group has a budget of CN¥3,000 for a workshop for 30 people. In this example, Codex proposes a garden fair with a craft exchange for **CN¥2,500**. Antigravity proposes an indoor workshop at the library for **CN¥2,700**, including an instructor.

![Side-by-side budgets from Codex and Antigravity for the same workshop](images/answers.png)

The garden proposal costs CN¥200 less and sets aside CN¥500 for bad weather, but it leaves the backup venue open. If the date is fixed, the library reduces the risk of postponement.

The handoff below combines the library venue with the craft exchange from the garden proposal. Codex receives this brief to draft a volunteer invitation. The project board tracks recruitment, venue confirmation and materials.

| Handoff for the invitation | Project board |
| --- | --- |
| ![Selected plan and instructions for drafting the volunteer invitation](images/handoff.png) | ![Four workshop tasks grouped by status](images/board.png) |

*The screenshots use simulated accounts, model labels, answers and usage data.*

## Getting started

**Current release** · Version 0.3.0 is a macOS source preview with a Chinese interface. Support for additional desktop platforms is planned.

After building the app as described below, select **体验协作示例** (Collaboration example) on the home screen. The offline example uses a different budget breakdown and includes two prepared proposals, a review and an editable handoff. It requires no account or model calls.

| Task | Steps |
| --- | --- |
| Connect an assistant | Add a connection in **设置 → 账号** (Settings → Accounts), enable the account under **Agent**, then choose a model under **模型**. |
| Compare answers | Start a conversation, choose the first assistant and select **加一位** (Add assistant) to add another. Submit the question and materials once. |
| Request a review | Choose **加评审** (Add reviewer) before sending or **邀请评审** (Request review) after the answers arrive. Reviewers receive the question, materials and complete answers for that turn, including generated documents. |
| Hand off work | Select **接着做** (Continue) under an answer or review. Edit the handoff, select the assistant and permissions, then choose **开始新对话** (Start new conversation). |
| Track a task | Select **加入看板** (Add to board), enter a title and choose **创建任务** (Create task). The task links back to the conversation. |

**⌘K** searches local conversation titles and content across projects, plus conversation titles from supported clients. **用量** reports requests, tokens and estimated costs by project, workspace, account and model.

## Supported assistants

- **Built-in assistant.** FewPeers supports the DeepSeek, Zhipu GLM and Gemini APIs. It can also use supported subscriptions through a locally signed-in Codex or Antigravity client.
- **External assistants.** Codex, Antigravity, Cursor, Grok and Pi require the corresponding client. Available models and features depend on the client and account.

Each answer, review and handoff runs separately. Tool use can generate additional requests. Pi uses its own billing configuration. Provider bills determine actual charges.

**Data and permissions.** Parallel answers and reviews run with read-only permissions, which still allow data to be read and sent to the selected service or client. Check recipients, workspaces and permissions before sharing files. FewPeers stores conversations and images in a local database without additional application-level encryption. See [Privacy](PRIVACY.md).

## Building on macOS

This preview targets macOS 13.3 or later and has been tested on Apple silicon. Building requires Xcode Command Line Tools, Go 1.25 or later, Node.js 22.18 or later and npm. Run the following commands in the source directory.

```sh
make app
open build/FewPeers.app
```

The first build downloads dependencies and Electron. The build targets the current Mac’s architecture and uses an ad hoc signature without Apple notarization.

## Source overview

- **Independent conversations.** The [composer](ui/composer.tsx) collects the question and participants. The [workbench service](internal/workbench/service.go) schedules individual jobs. In the [request builder](internal/workbench/context.go), `buildRequest` assembles each assistant’s own conversation history.
- **Review requests.** In the [review scheduler](internal/workbench/review.go), `prepareReviews` checks the candidate answers and reviewers. [`buildReview`](internal/workbench/context.go) combines the question, materials and complete answers in a separate request.
- **Handoff scope.** [`TransferDialog`](ui/collaboration.tsx) handles previews and edits. The [handoff tests](tests/chat-view.mjs) cover selected exchanges and full conversations.

Run `make test` from a graphical macOS session with Python 3 and Google Chrome. For Playwright Chromium, run `make ui` and `npx playwright install chromium` first. Run `make core-test` for Go tests and static checks alone.

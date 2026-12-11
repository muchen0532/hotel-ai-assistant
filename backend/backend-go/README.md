# Go/Eino Hotel Concierge Backend

Go implementation of the hotel's Python/LangGraph workflow. The existing Vue frontend uses the same login, streamed chat, and approval-polling APIs without a Go-specific code path.

中文检索：酒店智能助手、Go/Eino 后端、酒店 FAQ、客房送物、客房控制、礼宾服务、Qdrant 检索增强、SSE 流式对话、人工确认（HITL）、对话状态持久化、挂起与恢复。

## Run locally

1. Use Go 1.25 or later and the existing hotel PostgreSQL database. For a disposable local database, use the project-local `db/postgres_schema.sql` and `db/postgres_data.sql` files (the repository ignores `db/`). The Go backend creates its own `go_chat_state` table; the database account needs permission to create it (or an administrator must provision it).
2. Start Qdrant with the hotel's seeded knowledge collections (see the project-local `db/gen_collections.py`). Go uses the Qdrant HTTP endpoint (default port `6333`), not the gRPC port.
3. Set the environment variables below. Run `go run .` from this directory. Start the unchanged Vue frontend with `npm run dev` from `frontend`. Sign in with hotel code `NEXSTAY` and room `1204`. Only one backend should listen on port `8080`.

| Variable | Default / use |
|---|---|
| `DATABASE_URL` | `postgresql://postgres:postgres@localhost:5432/hotel_ai` |
| `PORT`, `LISTEN_ADDR` | Port `8080`; optionally override the entire listen address |
| `DEEPSEEK_API_KEY`, `DEEPSEEK_BASE_URL`, `DEEPSEEK_MODEL` | DeepSeek or a compatible model; default base URL `https://api.deepseek.com`, model `deepseek-chat` |
| `JINA_API_KEY`, `JINA_BASE_URL`, `JINA_MODEL` | Embeddings; defaults `https://api.jina.ai/v1`, `jina-embeddings-v3` |
| `QDRANT_URL`, `QDRANT_API_KEY` | Optional HTTP URL and API key; URL defaults to `http://localhost:6333` (or uses `QDRANT_HOST`) |

Chat responses are emitted as SSE after generation, as in the Python adapter. Graph progress and approval interrupts are streamed during the workflow. Conversation turns and pending approvals are stored in PostgreSQL; a fresh Go process can resume a Go-created approval. This does not migrate in-flight Python sessions.
Clients that already supply the Java API's optional `history` field may continue doing so; clients that omit it use the persisted Go conversation.

## General Q&A / 常识问答

General questions use the chat model without hotel tools or approval. Recognized factual questions such as “天上有几个太阳” reach the answer model directly. If no chat model is configured, the UI explains that general Q&A is not enabled; hotel FAQ answers can still be served from PostgreSQL.

For local development, start Ollama with an already installed model and point the Go backend at its [OpenAI-compatible endpoint](https://docs.ollama.com/api/openai-compatibility):

```powershell
$env:DEEPSEEK_BASE_URL = 'http://127.0.0.1:11434/v1'
$env:DEEPSEEK_MODEL = 'gemma3:4b'
$env:DEEPSEEK_API_KEY = 'ollama'
go run .
```

The `ollama` value is a local placeholder, not a hosted API credential.

## Approval workflow / 人工确认

1. Send a guest message to `POST /api/chat/stream`. An action emits an `interrupt`; it has **not** called the action adapter yet.
2. The reviewer sends `POST /api/chat/approve` with `{"thread_id":"<session_id>","approved":true}` (or `false` to reject).
3. The unchanged Vue client polls `GET /api/session/pending/<session_id>` until it receives `completed`.

The approval API retains the Python demonstration contract, not a production staff authentication boundary. Keep it on a trusted development network. Room control, delivery, and concierge actions use local demonstration adapters like the Python code: approval does not operate devices, dispatch hotel staff, or schedule real services.

## Optional recovery API / 幂等与断线恢复

- Send a stable `request_id` in the chat body. Reuse it only for retries of the same user operation. A new user action needs a new ID even if its text is identical. Different content with a reused ID returns HTTP 409.
- Use the operation ID (also returned in `X-Operation-ID` or an approval interrupt) with `GET /api/session/{id}/operations/{op}` after reconnecting. A missing record is not proof of failure while the initial request is still running.
- Specify `operation_id` when posting an approval to bind it to the intended request. Reposting the same decision returns the saved result. Legacy clients without operation IDs still work but do not get request-level deduplication or protection against an approval for an older operation being applied to the session's current pending turn.
- Approved local actions and their result commit together in PostgreSQL. This is a local action ledger, not a guarantee about an external work-order or room-control system. The tests replay a lost-response scenario; no fault-injection endpoints are exposed.

## Tests

Run `go test ./...` for classification, history and approval behaviour. Set `HOTEL_TEST_DATABASE_URL` to a disposable database seeded with the shared SQL files to also run the HTTP/PostgreSQL integration test. It recreates the backend handler against the same database to verify approval recovery. It uses controlled model and search responses and does not call paid providers.

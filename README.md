# Hotel AI Assistant | 酒店 AI 智能助手

A hotel concierge with a shared Vue chat UI and **three alternative backends**: Java/LangChain4j, Python/LangGraph, and Go/CloudWeGo Eino. Run one backend at a time.

三套后端共用同一个 Vue 前端，支持酒店 FAQ、设施查询、餐厅与景点推荐、常识问答、客控、客房送物和礼宾服务。Python 与 Go 支持人工确认（HITL）、挂起与恢复；Go 另有操作级幂等、断线回查和本地操作记录。

## Choose a Backend / 版本对比

| Capability | Java / LangChain4j | Python / LangGraph | Go / CloudWeGo Eino |
|---|---|---|---|
| Stack | Java 21, Spring Boot, Spring Data JPA | Python 3.11+, FastAPI, LangGraph StateGraph | Go 1.25+, Eino graph, `net/http` |
| Main distinction | Linear pipeline; optional client history; Java `seed` profile for building Qdrant collections | Native LangGraph interrupt/resume and PostgreSQL checkpointer | Eino workflow compatible with Python approval APIs, plus optional operation-level recovery |
| Conversation storage | PostgreSQL `chat_messages`; writes are scheduled after SSE completion | LangGraph PostgreSQL checkpoints and threaded state | PostgreSQL `go_chat_state`; restores Go-created pending approvals |
| Human approval for action intents | No; calls the local demo adapter directly | Yes; approval resumes tool execution, rejection skips it | Yes; same approval and polling APIs, with optional binding to a specific operation |
| Request ID, idempotent replay, operation lookup | Not implemented | No operation-level API; pending status is per conversation | Optional `request_id`, operation-specific status, replayable results, and a local action ledger |
| Qdrant connection | gRPC, usually `6334` | HTTP, set `QDRANT_PORT=6333` for a standard local instance | HTTP, defaults to `6333` via `QDRANT_URL` |

- **Java**: the simplest workflow to inspect. The [Java pipeline](backend/backend-java/src/main/java/com/hotel/ai/service/agent/AgentPipeline.java) runs classify → tools → reply. The [Qdrant seeder](backend/backend-java/src/main/java/com/hotel/ai/service/tools/QdrantSeeder.java) builds hotel-specific collections in the `seed` profile.
- **Python**: the reference implementation for human approval. The [LangGraph workflow](backend/backend-python/app/graph/pipeline.py) uses conditional routing and a persistent checkpoint to resume the pending action.
- **Go**: use this version to exercise stateful recovery. It can also send recognized factual questions directly to the chat model and return a stored FAQ answer when generation is unavailable. See the [Go setup, HITL and recovery guide](backend/backend-go/README.md).

The shared frontend and its core request formats are compatible; **stored conversations and pending approvals are not portable across backends**. Start a new conversation when switching. The existing Vue client polls session-level approval status. It does not yet send a stable `request_id` or use the Go operation lookup API automatically after a reconnect.

## End-to-End Flow / 完整流程

1. **Check in / 入住会话:** Vue posts the hotel code, room number, and display name to `POST /api/session/init`. The backend validates the hotel and room against PostgreSQL and returns a session ID and the hotel's display configuration.
2. **Send a turn / 发起对话:** Vue sends the session ID, hotel ID, and message to `POST /api/chat/stream`. The selected backend loads conversation context and classifies intent using local rules, with model fallback as needed.
3. **Route / 工具路由:** FAQ and facilities read structured PostgreSQL data. Restaurants and attractions can combine Jina embeddings and Qdrant search with PostgreSQL metadata and reranking. General questions use the chat model without a state-changing operation.
4. **Review actions / 人工确认:** Python and Go pause room control, delivery, and concierge requests before invoking the action adapter. Vue shows the pending state. A reviewer sends `POST /api/chat/approve`; approval runs the adapter, while rejection returns a cancellation message without running it. Vue polls `GET /api/session/pending/{session_id}` for the result. Java has no approval step.
5. **Show the result / 流式显示:** Vue renders SSE text and metadata, including cards, traces, and follow-up suggestions. SSE transport does not mean the upstream model streams tokens directly to the browser. Pending approval and an external action taking effect are separate states.

| Request type | Example | Normal path |
|---|---|---|
| General Q&A / 常识问答 | 天上有几个太阳？ | Chat model; no hotel tools or approval |
| FAQ or facilities / 酒店信息 | 早餐几点开始？泳池在哪里？ | PostgreSQL lookup |
| Recommendation / 餐厅和景点 | 推荐一家附近的餐厅 | Qdrant retrieval + PostgreSQL metadata |
| Guest action / 客控、送物、礼宾 | 把空调调到 22 度、送两条毛巾、明早叫醒 | Demo adapter; Python and Go wait for approval first |

**Demo boundaries / 当前边界:** The action adapters do not control real devices, dispatch staff, or schedule real wake-up calls. A Go action ledger entry records the local request, not real-world completion. The approval endpoint follows the demo API contract; do not expose it as a production staff authentication system. Go's replay and lookup apply to requests with stable operation identities, not a blanket exactly-once guarantee for external systems.

## Run Locally / 本地启动

### 1. Prepare the services / 准备依赖

- **PostgreSQL:** Use an initialized hotel database. In a development environment with the local `db/postgres_schema.sql` and `db/postgres_data.sql`, apply the schema before the sample data. The repository ignores `db/`; these SQL files are not part of a fresh clone. For the repository-only frontend preview, use the mock server below.
- **Chat model:** Configure the selected backend's chat endpoint, model, and credential. Go can also use a local Ollama model through its OpenAI-compatible endpoint. See the Go guide for the settings. Without a configured Go chat model, general Q&A reports that it is disabled instead of returning a generic system error.
- **Semantic search:** Configure Jina embeddings and the hotel's Qdrant collections. Use matching embeddings for indexing and retrieval. Java reads the collection name from the hotel record; Python and Go look for `<hotel_id>_knowledge`.

### 2. Start one backend / 选择一个后端

| Backend | Configuration | Start command |
|---|---|---|
| Java | Use [`application-example.yml`](backend/backend-java/src/main/resources/application-example.yml) as a guide for Spring datasource, LangChain4j chat settings, Jina, and Qdrant. | From the repository root: `mvn -f backend/backend-java/pom.xml spring-boot:run` |
| Python | From `backend/backend-python`, install `requirements.txt`, configure `.env` based on [`.env.example`](backend/backend-python/.env.example), set `LANGGRAPH_CHECKPOINTER_URL`, and use the Qdrant HTTP port. | From `backend/backend-python`: `python main.py` |
| Go | Set `DATABASE_URL` and the model and Qdrant environment variables in the [Go guide](backend/backend-go/README.md). The database account needs the Go tables pre-provisioned or permission to create them. | From `backend/backend-go`: `go run .` |

Verify schema compatibility when running Python against a local database: its [FAQ and restaurant queries](backend/backend-python/app/tools/db_tools.py) reference `faqs.sort_order` and `restaurants.price_level`. Go uses `faqs.priority` and `restaurants.price_range` from the local hotel schema.

### 3. Start the shared frontend / 启动 Vue 前端

```sh
cd frontend
npm ci
npm run dev
```

Open [http://localhost:5173](http://localhost:5173). Vite proxies `/api` to `http://localhost:8080` by default. For a backend on another port, set `VITE_API_BASE` before starting Vite. With the local seed data, the demo hotel code is `NEXSTAY` and room `1204`.

**Frontend-only preview / 无需后端预览:** Run `node mock-server.mjs` in `frontend`, then start Vite in a second terminal. The mock server uses port `8080` and demo responses; it is not a fourth application backend and does not exercise persistent approval or recovery.

## Screenshots / 项目截图

![Hotel check-in and chat entry](docs/screenshot/index.png)

- Queries: [Hotel FAQ](docs/screenshot/faq-wifi.png), [facilities](docs/screenshot/facilities.png), [restaurants](docs/screenshot/restaurant.png), [romantic dinner](docs/screenshot/restaurant-romantic.png), [attractions](docs/screenshot/attractions.png).
- Guest services: [Room control](docs/screenshot/room_control.png), [delivery](docs/screenshot/delivery.png), [extra bed](docs/screenshot/delivery-extra_bed.png), [wake-up](docs/screenshot/concierge-wakeup.png), [human approval](docs/screenshot/human-in.png).

# hotel-ai-assistant

An AI-powered hotel concierge with RAG, tool routing, streaming chat, and human approval for service requests.

酒店 AI 智能助手：支持酒店 FAQ、设施查询、餐厅与景点推荐、客房控制、送物与礼宾服务，以及人工确认（HITL）、挂起恢复和多轮对话。

---

## 🌟 Project Overview / 项目概览

Hotel AI Assistant is an AI dialogue system designed for hotel service scenarios.
It supports users in obtaining restaurant recommendations, attraction information, frequently asked questions, room service, and concierge services through natural language.

System Integration:
- Enhanced generation of RAG retrieval based on Qdrant
- Intent recognition and tool routing (FAQ / facilities / restaurants / attractions / guest room control / delivery / concierge)
- Java, Python, and Go backends share the Vue frontend; start one backend at a time
- Rich interactive frontend using Vue 3 + TypeScript

---

Hotel AI Assistant 是面向酒店服务场景的 AI 对话系统。  
支持用户通过自然语言获取餐厅推荐、景点信息、常见问题、客房服务及礼宾服务等能力。

系统融合：
- 基于 Qdrant 的 RAG 检索增强生成
- 意图识别与工具路由（FAQ / 设施 / 餐厅 / 景点 / 客控 / 送物 / 礼宾）
- Java、Python、Go 三套后端共用 Vue 前端，按需启动其中一套
- Vue 3 + TypeScript 富交互前端

---

## 🛠️ Tech Stack / 技术栈

### Frontend / 前端
- Vue 3 + TypeScript + Vite

### Backend A — Java / 后端 A（LangChain4j）
- Spring Boot 3.3.5 · Java 21
- Spring Data JPA · PostgreSQL · Lombok
- LangChain4j（AI 编排层）
- Qdrant（向量数据库 · RAG）
- Jina Embeddings v3

### Backend B — Python / 后端 B（LangGraph）
- Python 3.11+
- FastAPI · uvicorn
- LangGraph 0.2+（StateGraph · conditional edges · human-in-the-loop · checkpointer）
- LangChain OpenAI-compatible（DeepSeek）
- SQLAlchemy async · asyncpg
- Qdrant async client

---

### Backend C — Go / Go 后端（CloudWeGo Eino）
- Eino graph, net/http SSE, PostgreSQL, Qdrant, and OpenAI-compatible model endpoints
- [Go setup and API verification / Go 后端启动与验证](backend/backend-go/README.md)

## 🔀 Backend Options / 后端架构

All backends can serve the existing Vue frontend on port `8080`. Start one at a time. The Go backend implements the Python approval API; it does not read LangGraph's existing checkpoints.

| Capability | Java | Python | Go |
|---|---|---|---|
| Orchestration | LangChain4j | LangGraph | CloudWeGo Eino |
| SSE | Yes | Yes | Yes |
| Human approval, pause and resume | No | Yes | Yes |
| Conversation persistence | `chat_messages` | LangGraph checkpoints | PostgreSQL `go_chat_state` |
| Operation ID, idempotent replay, and reconnect lookup | No | No | Yes, optional |

### Backend Highlights / 各版本特点

- **Java / LangChain4j:** Linear classify → tools → reply pipeline. Supports client-provided conversation history and a Qdrant `seed` profile. No human approval step.
- **Python / LangGraph:** Conditional routing and PostgreSQL checkpoints support human approval, suspension, and resumption. A rejected action does not invoke its tool.
- **Go / Eino:** Preserves the Python approval and polling APIs. Adds optional `request_id`, idempotent replay, operation lookup after reconnecting, and a local action ledger. The current Vue client does not use the operation-level recovery API automatically. See the [Go backend guide](backend/backend-go/README.md) for setup and examples.



---

## ⚙️ Configuration / 配置

### Java（`application.yml`）
```yaml
spring.datasource.url: jdbc:postgresql://localhost:5432/hotel_ai
qdrant.host: localhost
qdrant.port: 6334
qdrant.score-cutoff: 0.3
```

### Python（`.env`）
```env
DEEPSEEK_API_KEY=your_key
DATABASE_URL=postgresql+asyncpg://user:password@localhost:5432/hotel_ai
QDRANT_HOST=localhost
QDRANT_PORT=6334
QDRANT_SCORE_CUTOFF=0.3
LANGGRAPH_CHECKPOINTER_URL=postgresql://user:password@localhost:5432/hotel_ai
PORT=8080
```

---

## 🤖 Agent Pipeline / 智能体流程

```
用户输入
   │
   ▼
Node 1: Intent Classification（意图识别）
   规则匹配 → LLM fallback
   │
   ├─ 操作类（客控 / 送物 / 礼宾）
   │      │
   │      ▼  [Python / Go]
   │   Human-in-the-loop（interrupt 挂起 · 等待确认）
   │      │
   ▼      ▼
Node 2: Tool Execution（工具执行）
   FAQ → PostgreSQL
   设施 → PostgreSQL
   餐厅 → Qdrant + PostgreSQL + Rerank
   景点 → Qdrant RAG + PostgreSQL + Rerank
   客控 / 送物 / 礼宾 → 本地操作适配器（未接真实酒店系统）
   │
   ▼
Node 3: Response Generation（回复生成）
   操作类 → 确认 / 拒绝模板
   查询类 → LLM 结合 tool_results 生成
```

### Request Lifecycle / 请求流程

1. The Vue frontend creates a guest session with `POST /api/session/init` and sends each message to `POST /api/chat/stream`.
2. The backend classifies the message, then uses a hotel tool or answers through the chat model. `general` is supported by all three backends when a chat model is configured; it does not require approval.
3. In Python and Go, action requests pause until `POST /api/chat/approve`. Vue polls `GET /api/session/pending/{session_id}` for the result. The demo action adapters are not connected to real hotel systems.

### Supported Intents / 支持的意图

| Intent | 描述 | 示例 |
|---|---|---|
| `faq` | 基础信息 | WiFi 密码、早餐时间、退房时间 |
| `facilities` | 设施查询 | 泳池、健身房、SPA |
| `restaurant` | 餐厅推荐 | 浪漫晚餐、家庭聚餐 |
| `attractions` | 景点推荐 | 文化景点、自然公园 |
| `room_control` | 客房控制 | 空调、灯光、窗帘、勿扰 |
| `delivery` | 客房送物 | 毛巾、矿泉水、牙刷、送餐 |
| `concierge` | 礼宾服务 | 叫醒、叫车、行李寄存、门票 |
| `general` | 通用对话 | 其他问题，LLM 自由回答 |

---

## 📸 Screenshots / 项目截图

**Index / 首页**  
![Index](docs/screenshot/index.png)

**Room Control / 房间控制**  
![Room Control](docs/screenshot/room_control.png)

**Restaurant / 餐厅推荐**  
![Restaurant](docs/screenshot/restaurant.png)  
![Restaurant Romantic](docs/screenshot/restaurant-romantic.png)

**Attractions / 景点推荐**  
![Attractions](docs/screenshot/attractions.png)

**Facilities / 酒店设施**  
![Facilities](docs/screenshot/facilities.png)

**Delivery / 客房服务**  
![Delivery](docs/screenshot/delivery.png)  
![Extra Bed](docs/screenshot/delivery-extra_bed.png)

**Concierge Wakeup / 礼宾叫醒**  
![Concierge Wakeup](docs/screenshot/concierge-wakeup.png)

**FAQ WiFi / 常见问题-网络**  
![FAQ WiFi](docs/screenshot/faq-wifi.png)

**Human-in-the-loop (HITL) / 人工审批流程**  
![Human in the loop](docs/screenshot/human-in.png)

<details>
<summary><strong>Go / Eino: Before and after approval / 人工确认前后</strong></summary>

1. **Waiting for approval / 等待确认:** The towel request is pending.

   ![Go/Eino towel request waiting for approval](docs/screenshot/go-human-in-1.png)

2. **Approved (local demo) / 已确认（本地演示）:** The reply shows that the local delivery adapter ran.

   ![Go/Eino towel request confirmed by the local demo adapter](docs/screenshot/go-human-in-2.png)

</details>

**Go / Eino: Reconnect and idempotent retry / 断线回查与幂等重试**

![After simulated approval response loss, Go retrieves the completed operation and returns the saved result on retry; PostgreSQL still has one local action record.](docs/screenshot/go-idempotent-retry.png)

The integration test simulates a lost approval reply. Reconnecting and retrying the same operation returns its saved result without creating another local action record.

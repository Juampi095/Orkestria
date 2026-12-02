# Orkestria

**Intelligent Business Workflow Automation**  
*Automate processes. Orchestrate operations. Stay in control.*

Orkestria is an AI-assisted business workflow automation platform for designing, executing, and monitoring repeatable business processes.

It combines a visual workflow builder, a deterministic execution engine, execution history, and controlled AI capabilities. Users will be able to create workflows manually or generate a draft from natural-language instructions, validate it, and approve it before publication.

> **Project status:** In development. Product scope and technical architecture are documented; implementation is starting with the repository foundation. Features described in the product brief are planned unless explicitly marked as implemented.

## Goals

- Demonstrate backend engineering with Go and PostgreSQL.
- Build a visual frontend with React, Vite, and TypeScript.
- Implement a focused workflow engine with durable execution state and bounded workers.
- Integrate LLM capabilities through a provider abstraction.
- Expose selected capabilities through a local MCP server.
- Maintain automated tests, Docker-based development, and GitHub Actions CI.
- Keep public demonstrations safe and free from paid API consumption.

## Technology stack

| Area | Technology |
|---|---|
| Backend | Go |
| Frontend | React, Vite, TypeScript |
| Database | PostgreSQL |
| Workflow editor | React Flow (planned) |
| AI providers | Gemini API for controlled local experiments, optional Ollama, MockAIProvider |
| Agent interoperability | Model Context Protocol (MCP), local STDIO transport for MVP |
| Local environment | Docker, Docker Compose |
| CI | GitHub Actions |

Exact dependency versions and implementation choices must follow the architecture specification and be recorded during implementation.

## Repository structure

```text
orkestria/
├── CLAUDE.md                         # Permanent project instructions (created during Milestone 0)
├── README.md
├── docs/
│   ├── product/
│   │   └── product-brief.md
│   ├── architecture/
│   │   └── architecture-spec.md
│   └── prompts/
│       ├── backend-prompt.md
│       └── frontend-prompt.md
├── backend/
├── frontend/
├── .github/
│   ├── PULL_REQUEST_TEMPLATE.md
│   └── workflows/
├── docker-compose.yml                # Created during Milestone 0
└── Makefile                          # Created during Milestone 0
```

The Backend and Frontend are separate applications inside one monorepo. Their code, dependencies, and build processes remain separate while sharing product and architecture documentation.

## Documentation

- [Product Brief](docs/product/product-brief.md): product vision, target users, value proposition, MVP scope, user journey, and success criteria.
- [Architecture Specification](docs/architecture/architecture-spec.md): architecture decisions, domain model, workflow graph rules, node contracts, execution semantics, persistence, APIs, security, MCP, and implementation milestones.
- [Backend Prompt](docs/prompts/backend-prompt.md): individual workflow for backend engineering tasks.
- [Frontend Prompt](docs/prompts/frontend-prompt.md): individual workflow for frontend engineering tasks.
- [Pull Request Template](.github/PULL_REQUEST_TEMPLATE.md): problem, solution, validation, and risk summary for each PR.

## Primary demonstration scenario

The MVP's reference scenario is lead intake and routing:

1. Receive a request through a webhook.
2. Validate required fields.
3. Classify the inquiry using a configured AI node.
4. Route it through a condition.
5. Send the result to a controlled endpoint.
6. Store an inspectable execution history.

The public demo will use fictional data, fixed sample workflows, controlled endpoints, and mock AI responses. It will not expose the developer's paid API credentials or arbitrary outbound HTTP execution.

## Local development

Local setup instructions and supported commands will be added as part of Milestone 0 after the Go module, frontend application, Docker Compose environment, and Makefile are initialized. Do not assume commands are available until they are documented and implemented.

## Cost and credential policy

- No paid API credentials are used by the public demo.
- `MockAIProvider` is the default provider for public demonstrations and automated tests.
- Gemini API may be used only for controlled local development while respecting the provider's current Free Tier limits and terms.
- Ollama is an optional local alternative and is not a hardware prerequisite.
- API keys and encryption keys must remain outside source control and browser bundles.

## Current implementation milestones

See the [Architecture Specification](docs/architecture/architecture-spec.md#15-implementation-order) for the complete milestone plan. The first milestone is repository foundation only; business functionality must not be added until the foundation passes its quality gates.

## License

No license has been granted at this stage. The repository is public for portfolio review, but public visibility alone does not grant general permission to reuse, redistribute, or create derivative works. A license may be added later if the project is intentionally released as open source.

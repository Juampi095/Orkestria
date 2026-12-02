# Orkestria — Product Brief v1.0

**Product:** Intelligent Business Workflow Automation Platform  
**Tagline:** Automate processes. Orchestrate operations. Stay in control.  
**Status:** MVP scope defined — implementation not started  
**Repository:** `orkestria`  
**Product type:** Portfolio project with a demonstrable, locally runnable MVP

---

## 1. Product vision

Orkestria is an AI-assisted business workflow automation platform that helps users design, execute, and monitor repeatable business processes.

It combines a visual workflow builder, a deterministic workflow engine, execution history, and controlled AI capabilities. Users can create workflows manually or ask an AI assistant to draft a workflow from a natural-language description. The resulting definition must be validated and approved before it can be published.

Orkestria is intended to demonstrate strong backend engineering as well as practical AI integration. It is not intended to be a clone of n8n, Zapier, or Make, and the MVP will deliberately support a limited set of well-defined node types rather than hundreds of integrations.

## 2. Problem statement

Small businesses and operational teams often handle repetitive processes manually or across disconnected tools. Common examples include receiving requests, validating data, classifying inquiries, routing information, calling external services, and notifying responsible people.

These processes can be difficult to maintain when their steps are scattered across applications or when failures are not easy to inspect. Users also may find it difficult to translate a business requirement into a working automation.

Orkestria addresses this problem by providing:

- A visual way to define and understand a process.
- A controlled execution engine that runs known, validated steps.
- A traceable history of each execution and its node-level outcomes.
- AI assistance for drafting workflows and performing bounded classification or extraction tasks.

## 3. Product positioning

**Positioning statement:** Orkestria helps businesses turn repeatable operational processes into configurable, observable workflows, with AI assistance where it adds value and deterministic execution where reliability matters.

Orkestria will differentiate itself in the portfolio through engineering quality and a focused product experience:

- Its own workflow execution engine.
- Explicit workflow validation and immutable published versions.
- Persistent execution state, bounded retries, and failure visibility.
- A constrained AI assistant that proposes workflows rather than autonomously publishing them.
- MCP tools that expose authorized workflow capabilities to compatible AI clients.
- A public demonstration mode that does not consume the developer's paid API credentials.

The MVP is not a feature-for-feature competitor to established automation platforms. It is a focused implementation that demonstrates how to design a reliable automation product.

## 4. Target users

### Primary users

1. **Small-business operators** who need to automate repeatable intake, classification, routing, and notification processes.
2. **Operations teams** that need visibility into what ran, what failed, and what needs attention.
3. **Technical users and developers** who need to connect HTTP APIs and webhooks through explicit workflow steps.

### Initial ideal user

A small business that receives requests from a website form and needs to validate the submitted information, classify the request, route it according to a rule, call a controlled external endpoint, and retain an audit trail.

## 5. Core user needs

Users should be able to:

- Understand a workflow visually before activating it.
- Create and edit workflows without writing arbitrary code.
- Validate a workflow before publishing it.
- Start workflows manually or through a webhook.
- Inspect the status and output of each execution step.
- Understand why an execution failed.
- Retry eligible failures without blindly duplicating external side effects.
- Use AI to draft a workflow while retaining human approval and control.
- Connect compatible AI clients through permission-scoped MCP tools.

## 6. Primary MVP user journey

### Lead intake and routing

A business receives a new inquiry through a website form.

1. A webhook trigger receives the request.
2. A validation step checks required fields.
3. An AI classification node assigns the inquiry to one of a predefined set of categories.
4. A condition node selects the appropriate branch.
5. An HTTP action sends the result to a controlled endpoint or demo receiver.
6. A notification/action step records or presents the result.
7. The execution history stores the status, outputs, and any errors for inspection.

The same workflow may be drafted by describing the desired process in natural language. The generated definition must pass server-side validation and be reviewed by the user before it is published.

The public demonstration will use fictional data and controlled endpoints. It will not send requests to arbitrary destinations.

## 7. Functional scope

### 7.1 Workflow authoring

- Create, edit, save, publish, pause, and archive workflows.
- Use a visual node-and-edge editor.
- Configure supported node types.
- Validate graph structure and node configuration.
- Save immutable, numbered workflow versions.
- Keep editor layout metadata separate from execution semantics.

### 7.2 Workflow execution

- Start a workflow manually or through a webhook.
- Validate the published workflow version before execution.
- Execute one node at a time within a given execution.
- Process multiple independent executions concurrently with bounded workers.
- Persist execution and node-execution state.
- Record events and outputs for inspection.
- Support bounded retries, timeouts, cancellation requests, and recovery of expired worker leases.
- Use at-least-once job processing and idempotency controls; do not claim exactly-once external side effects.

### 7.3 MVP node types

| Category | Node type | Purpose |
|---|---|---|
| Trigger | `trigger.manual` | Start a run through an authenticated manual request. |
| Trigger | `trigger.webhook` | Start a run from an authenticated HTTP webhook. |
| Action | `action.http` | Call a controlled external HTTP endpoint. |
| Data | `data.transform` | Map and transform values using a constrained expression format. |
| Logic | `logic.condition` | Select a true/false path using typed comparisons. |
| AI | `ai.classify` | Classify input into a configured set of categories. |
| AI | `ai.extract` | Extract configured fields from unstructured input. |

No node may execute arbitrary JavaScript, Python, shell commands, or code generated by an LLM.

### 7.4 Execution observability

- List and inspect workflow executions.
- Inspect node-level states, attempts, duration, outputs, and errors.
- Display a chronological execution event history.
- Redact secrets and sensitive values from logs and displayed results.

### 7.5 AI assistant

- Accept a natural-language description of a desired automation.
- Produce a structured workflow draft using only supported node types.
- Validate the generated structure and node configuration.
- Explain validation errors and allow the user to revise the draft.
- Require explicit human review and approval before publication.

AI nodes must return structured, validated outputs. AI does not choose arbitrary branches, publish workflows, or execute tools outside the configured permissions.

### 7.6 MCP integration

The MVP will expose a local MCP server using STDIO so a compatible local client, such as Claude Desktop, can discover and call authorized Orkestria tools.

Initial tools:

- `list_workflows`
- `get_workflow`
- `get_execution_status`
- `get_execution_logs`
- `execute_workflow`

Every tool must enforce authentication, scope checks, workspace authorization, and the same application use cases as the REST API. The public demo will not expose a remote MCP server.

## 8. Product and engineering principles

1. **Deterministic execution:** workflows are executed by explicit application logic, not by an unconstrained agent.
2. **Human control:** AI-generated workflows require validation and approval before publication.
3. **Traceability:** users can inspect what happened at workflow and node level.
4. **Safe extensibility:** new node types are added through explicit contracts and a node registry.
5. **Provider independence:** the domain depends on an AI provider abstraction, not on a specific model vendor.
6. **Cost safety:** public demonstrations must not spend the developer's paid API credits.
7. **Security by design:** credentials, tenant boundaries, webhook secrets, and outbound HTTP requests are treated as security-sensitive.
8. **MVP discipline:** features that do not support the primary user journey or the portfolio's engineering goals are deferred.

## 9. Non-functional expectations

- Maintainable modular Go backend with hexagonal boundaries.
- React, Vite, and TypeScript frontend.
- PostgreSQL as the system of record and initial durable job queue.
- Docker-based local development.
- Automated formatting, linting, tests, and builds through GitHub Actions.
- Structured logs, health/readiness endpoints, bounded resource use, and explicit runtime limits.
- Unit and integration tests for domain rules, graph validation, persistence, worker semantics, API authorization, AI output validation, and MCP scopes.
- Clear documentation of setup, architecture, limitations, and demo behavior.

Detailed technical requirements and numeric limits are defined in `../architecture/architecture-spec.md`.

## 10. Security and demo constraints

- No secrets are committed to the repository or exposed to browser code.
- Provider API keys are used only in controlled local development environments.
- Public demo uses `MockAIProvider` and fictional data.
- Public demo workflows are fixed and allowlisted.
- Arbitrary outbound HTTP, user-managed connections, public webhooks, and unrestricted execution are disabled in the public demo.
- Authentication, workspace authorization, rate limits, request limits, SSRF protection, secret encryption, and log redaction are required according to the technical specification.

## 11. MVP non-goals

The MVP will not include:

- Hundreds of native service integrations.
- A public marketplace of nodes or templates.
- Arbitrary user-code execution.
- Cycles, loops, joins, parallel branches within one workflow, or subworkflows.
- Fully autonomous agents.
- Billing, subscriptions, or payment processing.
- Enterprise organization hierarchies or complex multi-tenant administration.
- Production-grade high availability or distributed deployment.
- Public use of the developer's paid LLM credentials.
- A remote/public MCP server.

## 12. Success criteria

The MVP is successful when a user can:

1. Create and configure a workflow in the visual editor.
2. Save and publish an immutable workflow version.
3. Start a workflow manually and through a webhook in a controlled environment.
4. Execute the supported node types with validated input and output contracts.
5. Inspect workflow and node execution history.
6. Understand failures and observe bounded retry behavior.
7. Generate a structured workflow draft with an AI provider, validate it, and approve it manually.
8. Use the local MCP server to access tools permitted by the token scopes.
9. Run the project locally using documented Docker-based instructions.
10. Run automated quality checks through GitHub Actions.
11. Demonstrate the public version without paid API consumption or access to sensitive credentials.

## 13. Project status

Orkestria is a portfolio project in the repository foundation and implementation stage. The product and technical MVP boundaries are defined; implementation status must be updated as milestones are completed.

Do not describe planned or simulated functionality as implemented. Public-facing documentation must clearly distinguish real local integrations from mocked public-demo behavior.

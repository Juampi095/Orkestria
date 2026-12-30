# Orkestria — instrucciones del proyecto

Plataforma de automatización de workflows de negocio asistida por IA: editor visual, motor de ejecución determinista propio, historial de ejecuciones e IA acotada (drafts de workflows, nodos classify/extract) y MCP local. Proyecto de portfolio, desarrollo **individual**.

## Fuentes de verdad (leer antes de decidir)

| Documento | Qué define |
|---|---|
| `docs/product/product-brief.md` | Visión, usuarios, alcance funcional, no-objetivos |
| `docs/architecture/architecture-spec.md` | ADRs, dominio, contratos, límites, seguridad, milestones (§15) y quality gates (§14) |
| `docs/api/openapi.yaml` | Contrato REST implementado (un test lo compara con las rutas del router) |
| `docs/prompts/backend-prompt.md` | Metodología para tareas de backend |
| `docs/prompts/frontend-prompt.md` | Metodología para tareas de frontend |

No reabrir decisiones aprobadas (ADR-001..010 en la spec; ADR-011 en adelante en `docs/architecture/decisions/`). Un cambio de arquitectura requiere un ADR breve. Si dos fuentes se contradicen: describir el conflicto y proponer solución antes de tocar la fuente de verdad. No inventar endpoints, tablas, estados ni reglas: distinguir **definido / inferencia razonable / pendiente de decisión**.

## Stack y estructura

```text
backend/    Go (módulo github.com/Juampi095/Orkestria/backend), net/http ServeMux, log/slog, pgx/v5
frontend/   React + Vite + TypeScript (strict), ESLint + Prettier, Vitest + Testing Library
docs/       producto, arquitectura y prompts
.github/    template de PR, workflow de CI y Dependabot (mensual, agrupado)
docker-compose.yml, Makefile, .env.example en la raíz
```

Backend — monolito modular con límites hexagonales. Layout actual y dirección de dependencias:

- `cmd/api` — entrypoint y wiring (config → logger → DB → HTTP).
- `cmd/migrate` — aplica/revierte migraciones (`up`, `down`, `status`); corre como paso separado, nunca dentro del API.
- `cmd/bootstrap` — crea una cuenta owner con su workspace (no hay registro público en el MVP); la contraseña solo por stdin.
- `internal/platform/config` — configuración por variables de entorno.
- `internal/adapters/httpapi` — router, handlers, middleware, ciclo de vida del servidor. Las rutas se declaran en `routes()`; toda ruta nueva va también a `docs/api/openapi.yaml` (si no, falla `TestOpenAPIDocumentsEveryRoute`).
- `internal/adapters/worker` — runtime del motor: un loop por worker (`WORKER_CONCURRENCY`, 0 lo apaga) que llama a `Engine.ProcessNext` con polling de 1 s, el reaper de leases vencidos y el apagado ordenado. Corre dentro del proceso del API (`cmd/api`), con su ciclo de vida separado.
- `internal/adapters/postgres` — persistencia y migraciones SQL embebidas (goose, `migrations/NNNNN_*.sql` con Up y Down). `postgres/postgrestest` crea la base temporal de los tests de integración; no importa `postgres` para poder usarse desde sus propios tests sin ciclos.
- `cmd/api/worker_integration_test.go` — runtime del worker con el wiring real: varios workers sin duplicar nodos y recuperación de un worker caído.
- `cmd/api/api_integration_test.go` y `cmd/api/execution_api_integration_test.go` — tests de API de punta a punta con el wiring real (aislamiento entre tenants y autorización, spec §14; el segundo cubre ejecuciones y webhooks). `cmd/api/ai_nodes_integration_test.go` — nodos de IA con el worker real y el Mock. `cmd/api/http_action_integration_test.go` — `action.http` con el worker real contra un servidor local: reintentos con la misma `Idempotency-Key`, respuestas fallidas, destino bloqueado y cancelación en vuelo.
- `internal/adapters/egress` — cliente HTTP saliente con protección SSRF (ADR-010): `Policy` revisa la IP en `net.Dialer.Control`, después del DNS (rangos no públicos, puertos 80/443/8080/8443, excepciones de `HTTP_EGRESS_ALLOWED_CIDRS`); `NewClient` sin proxy ni redirects, TLS ≥ 1.2; `Doer` implementa `application/execution.HTTPClient` (body ≤ 1 MiB, errores tipados).
- `internal/adapters/ai/mock` — proveedor de IA simulado y determinista (`application/execution.AIProvider`): tests, desarrollo y demo pública.
- `internal/adapters/ai/gemini` — proveedor real opcional (`AI_PROVIDER=gemini`), solo para desarrollo local con datos ficticios: Interactions API por REST, sin SDK, con `store: false`. Clasifica los fallos por código HTTP; sus errores nunca llevan la credencial, el texto enviado ni la respuesta. Sus tests usan un servidor falso.
- `internal/platform/ids` — generación de UUID v4 y de tokens aleatorios base64url (`NewToken`: public_id y secreto de webhooks) con la stdlib.
- `internal/domain/workflow` — agregado Workflow (ciclo de vida), versiones inmutables, registry de nodos, validación del grafo y evaluación de ValueExpressions y de los nodos puros (transform, condition). Sin dependencias fuera de la stdlib.
- `internal/domain/execution` — estados de ejecución, nodo y job (las transiciones las aplica el repositorio en SQL, en una transacción), registros de la cola, errores tipados de nodo y política de reintentos (backoff con jitter).
- `internal/domain/identity` — usuarios, workspaces, roles y sus permisos; validación de email, contraseña y nombre de workspace.
- `internal/application/auth` — login, renovación del token, usuario actual y bootstrap de la cuenta owner. Define sus puertos (`UserStore`, `OwnerStore`, `PasswordHasher`, `TokenIssuer`).
- `internal/adapters/security` — Argon2id (hash de contraseñas) y firma/verificación de JWT HS256.
- `internal/application/authoring` — casos de uso de autoría (crear, versionar, publicar, pausar, reanudar, archivar, consultar) con autorización por rol. Define sus puertos (`WorkflowStore`, `MembershipReader`); los repositorios de `postgres` los implementan. Expuestos por HTTP en `/api/v1/workflows` (M1.5); el workspace llega en el header `X-Workspace-ID` y la membresía la valida el caso de uso.
- `internal/application/execution` — casos de uso de ejecución (`Service`: ejecutar a mano, cancelar, consultar ejecución/nodos/eventos/listado, con autorización por rol; webhooks: `RotateWebhook`/`GetWebhook` para owner y editor y `StartFromWebhook`, que autentica el secreto por su SHA-256 en tiempo constante y deduplica por `Idempotency-Key`) y el motor (`Engine.ProcessNext`: toma un job, aplica cancelación y el límite de 10 minutos, corre el runner del nodo con un deadline de 30 s y registra éxito o fallo con reintentos). Los runners de `ai.*` están en `ai.go`: el proveedor devuelve la respuesta cruda y la valida el dominio (`workflow/ai.go`, `ParseResult`). El runner de `action.http` está en `http.go` (request, clasificación de errores, reintento solo de métodos idempotentes); los nodos con I/O se vigilan con `ExecutionStatus` cada 2 s y se cortan en vuelo si se cancela la ejecución. Define sus puertos (`ExecutionStore`, `WebhookStore`, `JobQueue`, `WorkflowReader`, `VersionReader`, `MembershipReader`, `HTTPClient`, `AIProvider`); `postgres.ExecutionRepository` es a la vez el store y la cola durable, y su `Create` vuelve a verificar que el workflow siga ACTIVE dentro de la transacción (`FOR SHARE` contra el `FOR UPDATE` de pausar). Expuestos por HTTP en `/api/v1/executions`, `/workflows/{id}/executions`, `/workflows/{id}/webhook` y el público `/api/v1/hooks/{publicId}` (rate limit propio por IP, validación de body/query/headers en `httpapi/webhooks.go`). Diseño de la cola, leases, cancelación y webhooks: ADR-014.
- El dominio **no importa** HTTP, PostgreSQL, SDKs ni providers; la aplicación no importa adaptadores.

Crear un paquete solo cuando tenga código real; nada de carpetas vacías ni interfaces sin consumidor. Las interfaces se definen en el paquete que las consume.

Frontend — layout objetivo en spec §13 (`src/app`, `features/*`, `components`, `lib`, `api`, `types`). Igual que en backend: carpetas cuando haya código. Separar el estado visual de React Flow del schema del backend (mapping explícito). Hoy:

- `src/api` — acceso al API: `schema.gen.ts` (generado con `make openapi-types`, no se edita; CI falla si no coincide con el contrato), `client.ts` (openapi-fetch; agrega el token, cierra la sesión ante un 401 del token vigente; `unwrap` devuelve los datos o lanza `ApiError`), `errors.ts` y `session.ts` (token en `sessionStorage`).
- `src/app` — rutas, `QueryClient` y estilos globales con los tokens de diseño (`global.css`); los estilos propios de cada componente van en CSS Modules.
- `src/features/auth` — login, guarda de rutas y renovación del token. `src/features/workspaces` — layout y workspace activo, que sale de la URL (`/w/:workspaceId`) y las pantallas leen con `useWorkspace`.
- `src/features/workflows` — dashboard: lista paginada, crear, pausar, reanudar y archivar. `permissions.ts` solo decide qué botones se muestran; los permisos los aplica el API. `useWorkflow` (el workflow con sus versiones) lo comparten el editor y las ejecuciones.
- `src/features/executions` — ejecutar a mano (`RunWorkflowButton`, corre la versión publicada), historial por workflow (`/workflows/:id/executions`, filtro en la URL) y detalle (`/executions/:id`: nodos, valores y timeline). Polling cada 2 s mientras no terminó; el detalle lee primero la ejecución y después nodos y eventos, para que la última lectura esté completa. `describeEvent.ts` traduce los tipos de evento del motor.
- `src/features/webhooks` — URL y secreto del webhook, en el panel del nodo `trigger.webhook`. El secreto solo existe en el resultado de la mutación mientras el diálogo está abierto: nunca va a la caché.
- `src/features/workflow-editor` — editor (se descarga aparte, con la ruta). `graph.ts` es puro: convierte entre la definición del API y el grafo de React Flow, y tiene las reglas de conexión y edición. El grafo es estado local; `queries.ts` guarda la versión y publica; `problems.ts` ubica los errores 422 en su nodo. `nodeCatalog.ts` replica `nodeSpecs` del backend: un tipo de nodo nuevo va en los dos. `config/` tiene los formularios: `configs.ts` y `expression.ts` leen la config guardada y devuelven `null` si no la entienden completa (se muestra sin editar, para no borrar nada). `draft.ts` guarda los cambios sin guardar en `sessionStorage` y los recupera si venció la sesión.
- `src/lib/json.ts` — JSON sin perder precisión en números grandes; las respuestas con JSON escrito por usuarios se leen con `unwrapExact`.
- `src/components` — piezas compartidas (`Dialog` sobre `<dialog>` nativo, `ErrorNotice`, `CopyField`, `ActionButton`). Un botón que puede desactivarse teniendo el foco (por ejemplo, mientras corre su pedido) usa `ActionButton` y no `disabled`, que le haría perder el foco al teclado. Lo que desaparece con el foco adentro se lo pasa a algo que queda (`focusMain` de `src/lib/focus.ts` si no hay nada más cercano; spec §17).
- Datos del servidor en TanStack Query, no en estado propio. Tests por comportamiento, con `src/test/fakeApi.ts` en lugar de `fetch`. En desarrollo Vite reenvía `/api` (sin CORS hasta M5).

## Comandos

`make help` lista todo. Los principales: `make up` (Postgres + API en Docker), `make check` (todos los checks de CI), `make backend-test-integration` (tests contra Postgres usando `DATABASE_URL` de `.env`; cada test crea su propia base temporal), `make db-migrate` / `db-rollback` / `db-status`. CI (`.github/workflows/ci.yml`) corre los mismos comandos.

## Convenciones

- Código, identificadores, nombres de archivo, errores y commits en **inglés**. Comentarios en **castellano**, solo cuando aportan contexto que el código no expresa.
- Go: `gofmt`, `go vet`, `golangci-lint` (config en `backend/.golangci.yml`, versión fijada en CI); errores envueltos con `%w` y contexto; `context.Context` como primer parámetro, nunca guardado en structs; timeouts en toda llamada externa.
- TS: strict, sin `any`; no `useEffect` para valores derivados; no `useMemo`/`useCallback` sin necesidad medida.
- Sin abstracciones prematuras, sin código muerto, sin dependencias sin justificar (evaluar primero la stdlib / lo ya instalado).

## Seguridad (no negociable)

- Ningún secreto en el repo, en logs ni en el bundle. `.env` es local; `.env.example` solo lleva valores de desarrollo. Las variables `VITE_*` son públicas.
- `DATABASE_URL` y cualquier credencial nunca se loguean ni se devuelven en errores HTTP.
- Endpoints públicos (`/readyz`, webhooks) no filtran detalles de infraestructura.
- Demo pública: solo `MockAIProvider`; los tests nunca llaman a un LLM real.
- Requests HTTP configurables por el usuario → adaptador con protección SSRF (ADR-010).

## Testing y calidad

- Quality gates de spec §14. Un milestone no termina hasta pasarlos.
- Tests de integración con PostgreSQL real: se activan con `ORKESTRIA_TEST_DATABASE_URL`; en CI corren contra un service container.
- Nunca afirmar que algo pasa sin haberlo ejecutado; reportar el resultado real, incluso si falla.

## Git

Modelo de branches:

| Branch | Rol | Recibe merges de |
|---|---|---|
| `main` | Estable, lo que se despliega | solo `develop` (release) o `hotfix/*` |
| `develop` | Integración: acá converge todo el trabajo | branches de feature |
| `feat/…`, `fix/…`, `chore/…`, `docs/…`, `refactor/…` | Una feature/tarea, corta y en inglés | — (se crean desde `develop`) |
| `hotfix/…` | Urgencia en producción | se crea desde `main`; se mergea a `main` **y** a `develop` |

- Nunca commitear directo en `main` ni en `develop`: todo entra por PR (el único commit directo fue el bootstrap de docs).
- PR de feature → `develop`. PR de release `develop` → `main` cuando se quiera desplegar.
- Conventional Commits (`feat:`, `fix:`, `chore:`, `docs:`, `test:`, `refactor:`, `ci:`), commits lógicos y pequeños.
- PRs con `.github/PULL_REQUEST_TEMPLATE.md`. No hacer push, PR ni merge sin pedido explícito.

## Code review profunda al cerrar cada feature o milestone (obligatoria)

Además de la review por unidad que piden los prompts, antes de abrir el PR de una feature o de cerrar un milestone se hace una **review profunda de todo el diff contra la branch base**. Clasificar hallazgos como `BLOCKER` / `SHOULD FIX` / `NICE TO HAVE`, corregir todo lo que no sea `NICE TO HAVE` antes del PR e incluir el resumen en la descripción del PR. La review la hace el subagente `reviewer` (`.claude/agents/reviewer.md`), con contexto limpio, para evitar el sesgo de quien escribió el código. Sus hallazgos se verifican (test o reproducción) antes de corregirlos. Criterios:

- **Código muerto:** nada de funciones, tipos, imports, archivos, scripts, flags, dependencias o configs sin uso; nada de código comentado ni logs temporales.
- **Clean code:** nombres que expresan intención, funciones cortas con una sola responsabilidad, sin efectos secundarios ocultos, sin números mágicos, errores manejados (nunca ignorados en silencio).
- **DRY:** sin lógica de negocio ni conocimiento duplicado. Pero no abstraer por una coincidencia: dos usos parecidos pueden quedar duplicados; extraer cuando el conocimiento es el mismo o aparece la tercera repetición.
- **SOLID donde aporta:** responsabilidad única por paquete/tipo, dependencias hacia adentro (dominio sin infraestructura), interfaces chicas definidas por el consumidor. No forzar patrones.
- **Arquitectura:** límites hexagonales respetados, sin imports en la dirección incorrecta, sin abstracciones prematuras.
- **Tests:** cubren happy path, errores y edge cases; prueban comportamiento, no implementación.
- **Seguridad y operación:** secretos, validación de entradas, logs sin datos sensibles, timeouts, contexto/cancelación.
- **Docs:** README, CLAUDE.md, contratos y ADR coherentes con el código real.

## Forma de trabajo

- Desarrollo individual: sin Slack, dailies, TL ni "validaciones con el equipo". El dueño decide producto y alcance.
- Trabajar por milestones (spec §15) y, dentro de ellos, por unidades completas: implementación + tests + review + checklist antes de avanzar. **No pasar al siguiente milestone sin revisión.**
- Detenerse a consultar ante cambios de alcance, contrato público, modelo de datos, seguridad, costos o arquitectura. Las decisiones reversibles y de bajo impacto: recomendar, avanzar y dejar constancia.
- Decisiones relevantes con el formato **problema → opciones → trade-off → recomendación → consecuencia**.

## Aprendizaje activo

El autor es desarrollador junior y usa el proyecto para formar criterio. Explicar en profundidad solo los conceptos nuevos o las decisiones con impacto (concurrencia, persistencia, seguridad, arquitectura, IA/MCP); ser breve en lo rutinario. Al cerrar cada unidad: qué problema se resolvió, trade-offs, riesgos, el concepto clave para mantenerla y, si aporta, una pregunta corta de autoevaluación.

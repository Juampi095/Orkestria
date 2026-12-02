# Orkestria — instrucciones del proyecto

Plataforma de automatización de workflows de negocio asistida por IA: editor visual, motor de ejecución determinista propio, historial de ejecuciones e IA acotada (drafts de workflows, nodos classify/extract) y MCP local. Proyecto de portfolio, desarrollo **individual**.

## Fuentes de verdad (leer antes de decidir)

| Documento | Qué define |
|---|---|
| `docs/product/product-brief.md` | Visión, usuarios, alcance funcional, no-objetivos |
| `docs/architecture/architecture-spec.md` | ADRs, dominio, contratos, límites, seguridad, milestones (§15) y quality gates (§14) |
| `docs/prompts/backend-prompt.md` | Metodología para tareas de backend |
| `docs/prompts/frontend-prompt.md` | Metodología para tareas de frontend |

No reabrir decisiones aprobadas (ADR-001..010). Un cambio de arquitectura requiere un ADR breve. Si dos fuentes se contradicen: describir el conflicto y proponer solución antes de tocar la fuente de verdad. No inventar endpoints, tablas, estados ni reglas: distinguir **definido / inferencia razonable / pendiente de decisión**.

## Stack y estructura

```text
backend/    Go (módulo github.com/Juampi095/Orkestria/backend), net/http ServeMux, log/slog, pgx/v5
frontend/   React + Vite + TypeScript (strict), ESLint + Prettier, Vitest + Testing Library
docs/       producto, arquitectura y prompts
.github/    template de PR y workflow de CI
docker-compose.yml, Makefile, .env.example en la raíz
```

Backend — monolito modular con límites hexagonales. Layout actual y dirección de dependencias:

- `cmd/api` — entrypoint y wiring (config → logger → DB → HTTP).
- `internal/platform/config` — configuración por variables de entorno.
- `internal/adapters/httpapi` — router, handlers, ciclo de vida del servidor.
- `internal/adapters/postgres` — persistencia.
- Futuro (spec §13): `internal/domain/*`, `internal/application/*`, ports. El dominio **no importa** HTTP, PostgreSQL, SDKs ni providers.

Crear un paquete solo cuando tenga código real; nada de carpetas vacías ni interfaces sin consumidor. Las interfaces se definen en el paquete que las consume.

Frontend — layout objetivo en spec §13 (`src/app`, `features/*`, `components`, `lib`, `api`, `types`). Igual que en backend: carpetas cuando haya código. Separar el estado visual de React Flow del schema del backend (mapping explícito).

## Comandos

`make help` lista todo. Los principales: `make up` (Postgres + API en Docker), `make check` (todos los checks de CI), `make backend-test-integration` (tests contra Postgres usando `DATABASE_URL` de `.env`). CI (`.github/workflows/ci.yml`) corre los mismos comandos.

## Convenciones

- Código, identificadores, nombres de archivo, errores y commits en **inglés**. Comentarios en **castellano**, solo cuando aportan contexto que el código no expresa.
- Go: `gofmt`, `go vet`; errores envueltos con `%w` y contexto; `context.Context` como primer parámetro, nunca guardado en structs; timeouts en toda llamada externa.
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

- Branches cortas en inglés: `feat/…`, `fix/…`, `chore/…`, `docs/…`. Nada se commitea directo en `main` salvo el bootstrap inicial.
- Conventional Commits (`feat:`, `fix:`, `chore:`, `docs:`, `test:`, `refactor:`, `ci:`), commits lógicos y pequeños.
- PRs con `.github/PULL_REQUEST_TEMPLATE.md`. No hacer push, PR ni merge sin pedido explícito.

## Forma de trabajo

- Desarrollo individual: sin Slack, dailies, TL ni "validaciones con el equipo". El dueño decide producto y alcance.
- Trabajar por milestones (spec §15) y, dentro de ellos, por unidades completas: implementación + tests + review + checklist antes de avanzar. **No pasar al siguiente milestone sin revisión.**
- Detenerse a consultar ante cambios de alcance, contrato público, modelo de datos, seguridad, costos o arquitectura. Las decisiones reversibles y de bajo impacto: recomendar, avanzar y dejar constancia.
- Decisiones relevantes con el formato **problema → opciones → trade-off → recomendación → consecuencia**.

## Aprendizaje activo

El autor es desarrollador junior y usa el proyecto para formar criterio. Explicar en profundidad solo los conceptos nuevos o las decisiones con impacto (concurrencia, persistencia, seguridad, arquitectura, IA/MCP); ser breve en lo rutinario. Al cerrar cada unidad: qué problema se resolvió, trade-offs, riesgos, el concepto clave para mantenerla y, si aporta, una pregunta corta de autoevaluación.

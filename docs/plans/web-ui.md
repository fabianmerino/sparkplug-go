# Plan: interfaz web del Primary Host

Estado: **aprobado** (ver [ADR-0002](../adr/0002-web-ui.md)). Cada fase tiene su issue.

## 1. Objetivo

Dar al Primary Host una consola web para operadores e integradores:

- ver en vivo los Edge Nodes, sus dispositivos, métricas y la salud de los drivers;
- enviar escrituras (DCMD) y rebirth con control de acceso y trazabilidad;
- ver tendencias de las métricas;
- más adelante, administrar la configuración (hoy en el config server).

Guías visuales: modo oscuro por defecto (salas de control) y modo claro de alto contraste; paleta Slate para superficies y Sky (`#0ea5e9`) como color de acción; colores de estado verde/ámbar/rojo/azul para online, advertencia, offline e información; tipografía Inter con números tabulares.

## 2. Lo que ya existe en el host

| Pieza | Estado | Hueco para la UI |
|---|---|---|
| REST (Gin): `/api/nodes`, `/api/devices`, `/api/metrics`, `POST /api/{nodes,devices}/command` | Funciona (verificado en la prueba end-to-end) | Sin filtros ni paginación: `/api/metrics` devuelve todo |
| WebSocket `/ws`: `NODE`, `DEVICE`, `METRIC`, `COMMAND_REQUEST/RESULT` | Funciona | `CheckOrigin` acepta cualquier origen |
| Salud de drivers | Métricas de nodo `Drivers/<nombre>/{Type,Status,Connected,LastError}` | Ninguno: la UI las interpreta |
| Autenticación | **No existe** | REST y WS permiten escribir en PLCs sin identificarse |
| Historial de métricas | No existe (solo el último valor) | Necesario para tendencias |
| Métrica escribible | El Edge lo sabe (`MetricInfo.Writable`), el host no | La UI no sabe qué métricas ofrecer para escritura |
| Config server (GoFr) | Servicio aparte con su propio dashboard HTML | Se integra en una fase posterior |

## 3. Stack recomendado

**SPA en React + TypeScript, compilada con Vite y embebida en el binario del host con `//go:embed`.**

| Capa | Elección | Por qué |
|---|---|---|
| Entrega | `embed.FS` en `sparkplug-host`, servida en `/` | Un binario y una imagen Docker; mismo origen que `/api` y `/ws` (sin CORS); funciona en plantas sin internet |
| Framework | React 19 + TypeScript + Vite | Es el ecosistema más grande para componentes de datos |
| Datos REST | TanStack Query | Caché, reintentos y estados de carga; el WebSocket actualiza esa misma caché |
| Tiempo real | WebSocket nativo con reconexión y backoff | El host ya lo expone; no hace falta Socket.IO |
| Rutas | TanStack Router | Rutas tipadas (`/nodes/:group/:node/devices/:device`) |
| UI | Tailwind CSS v4 + shadcn/ui sobre Base UI (`@base-ui/react`) | Componentes accesibles y copiados al repo, sin dependencia de un tema cerrado; Base UI es la base de primitivas mantenida activamente que shadcn/ui soporta como alternativa a Radix |
| Tablas | TanStack Table + virtualización | Miles de métricas sin degradar el render |
| Gráficas | uPlot | Muy liviano y rápido para series de tiempo de alta frecuencia (mejor que Recharts o Chart.js para tendencias en vivo) |
| Contrato API | OpenAPI 3.1 escrito junto al handler Gin, con tipos TS generados con `openapi-typescript` + `openapi-fetch` | Un solo contrato; si cambia un DTO de Go, el build de la UI falla |
| Calidad | Biome (lint/format), Vitest + Testing Library, Playwright (e2e) | Una sola herramienta rápida para lint y formato; Playwright cubre el e2e contra los simuladores |
| Paquetes | pnpm | Rápido y con lockfile estricto |
| i18n | Español por defecto, con textos centralizados (`i18next`) | Permite inglés después sin reescribir |

### Alternativas descartadas

- **HTMX + templ (todo en Go):** sin toolchain JS y muy bueno para formularios, pero las tablas en vivo, las tendencias y los diálogos de escritura tipados exigen mucho JS a mano. Es una opción razonable solo si se quiere un panel mínimo.
- **Svelte/SvelteKit:** bundles más chicos, pero menos ecosistema para tablas y gráficas industriales y una curva nueva para ti.
- **Next.js / Remix:** el SSR no aporta nada aquí y obliga a correr Node en planta junto al binario de Go.
- **Grafana:** excelente para tendencias, pero no sirve para comandos, rebirth ni administración. Puede complementar más adelante (por ejemplo, si el historial pasa a TimescaleDB), no reemplazar la UI.

## 4. Arquitectura

```
web/                      # proyecto pnpm (React + Vite)
  src/api/                # cliente generado desde OpenAPI + WebSocket
  src/features/           # nodes, devices, metrics, commands, auth, health
  src/components/ui/      # shadcn/ui
host/adapters/primary/web/
  embed.go                # //go:embed dist ; handler con fallback a index.html
  dist/                   # salida de `vite build` (no versionada; .gitkeep)
host/adapters/primary/rest/gin/openapi.yaml
```

- **Desarrollo:** `pnpm dev` (Vite en :5173) con proxy de `/api` y `/ws` a `:8080`, más `make run` para el host. Hot reload en los dos lados.
- **Build:** `make build-web` ejecuta `pnpm build` y copia el resultado a `host/adapters/primary/web/dist`. `make build-host` depende de ese paso.
- **Docker:** se agrega una etapa `node:22-alpine` que compila la UI antes de la etapa Go. La imagen final sigue siendo un solo binario.
- **Go sin la UI:** con la etiqueta `-tags noweb` el host sirve solo la API. Así `go test` y el CI de los módulos no necesitan Node.
- **Rutas:** la UI vive en `/` y la API se mantiene en `/api` y `/ws`. Las rutas desconocidas que no son de la API devuelven `index.html` (SPA).

## 5. Prerrequisitos en el backend (fase 0)

1. **Autenticación y roles.**
   - Usuarios locales en BBolt, contraseñas con argon2id, sesión en cookie `HttpOnly; Secure; SameSite=Strict` y protección CSRF para las peticiones que modifican.
   - Roles: `viewer` (lectura), `operator` (DCMD/NCMD y rebirth), `admin` (usuarios y configuración).
   - Se exige en REST y en el upgrade del WebSocket.
   - OIDC (Entra ID, Keycloak) queda como extensión posterior.
2. **WebSocket del mismo origen.** `CheckOrigin` valida el origen contra la configuración.
3. **Auditoría de comandos.** Quién escribió qué valor, en qué métrica, cuándo y con qué resultado. Endpoint `GET /api/audit`.
4. **Métricas escribibles.**
   - El Edge publica en el DBIRTH la propiedad Sparkplug `writable` (PropertySet) para cada métrica que lo sea.
   - El host la guarda en el dominio y la expone en el DTO.
   - La UI solo ofrece escribir esas métricas, con un input acorde al tipo.
5. **Filtros y paginación.** `GET /api/metrics?node=&device=&q=&limit=&cursor=`, y un `GET /api/summary` con los totales para la vista general.
6. **Estado del host.** `GET /api/host` devuelve el ID, si STATE está online, el broker y la versión.
7. **OpenAPI** con todos los DTOs, más un test que falle si una ruta Gin no está documentada.

## 6. Pantallas del MVP (fase 1)

1. **Login.**
2. **Vista general.**
   - Tarjetas: nodos online/offline/stale, dispositivos y drivers con problemas.
   - Lista de nodos con su estado, bdSeq, último dato y acceso directo a rebirth.
3. **Nodo.**
   - Dispositivos del nodo.
   - Salud de los drivers (a partir de las métricas `Drivers/*`), con `LastError` visible.
   - Métricas propias del nodo.
4. **Dispositivo.**
   - Tabla de métricas en vivo: nombre, valor, tipo, calidad y timestamp. La fila parpadea al cambiar y se ve atenuada si está STALE.
   - Búsqueda y filtro.
5. **Escritura.**
   - Diálogo con input según el tipo de dato (bool, entero con rango, float, string con largo máximo).
   - Confirmación con el valor actual y el nuevo.
   - Resultado vía `COMMAND_RESULT` y registro en la auditoría.
   - Solo disponible para el rol `operator` o superior.
6. **Tendencia rápida.**
   - Gráfica uPlot de una o varias métricas.
   - Buffer en el navegador con los últimos 15 minutos recibidos por el WebSocket (sin historial en el servidor todavía).
7. **Eventos.** Births, deaths, rebirths y comandos en orden cronológico.

## 7. Fases

| Fase | Entregable | Criterio de aceptación |
|---|---|---|
| **0 — Backend** | Autenticación y roles, WS mismo origen, auditoría, `writable`, filtros, `/api/host`, OpenAPI | Tests Go; REST y WS responden 401/403 sin sesión o sin rol; e2e con simuladores |
| **1 — MVP UI** | Esqueleto `web/`, embed, Docker y CI; pantallas 1 a 7 | Playwright contra el stack de simuladores: login, ver los 4 dispositivos, escribir `holding_reg01` y ver el cambio, rebirth, sesión de viewer sin botones de escritura |
| **2 — Historial** | Almacén de historial en el host (BBolt por métrica con retención configurable; interfaz `ports.MetricHistory` para poder cambiarlo a TimescaleDB), `GET /api/metrics/{id}/history`, tendencias de rango libre y export CSV | Tendencia de 24 h fluida; la retención borra lo viejo |
| **3 — Configuración** | Pantallas del config server (ajustes, guardado vs aplicado, changelog, export/import) y edición validada de los archivos de dispositivos de cada driver | Un cambio inválido se rechaza con su motivo; uno válido se aplica por hot reload y se ve en la salud del driver |
| **4 — Operación** | Alarmas simples (umbral y estado por métrica) con reconocimiento, administración de usuarios, OIDC opcional (**hecho salvo OIDC**, que sigue como extensión) | Según el alcance que se acuerde |

Dimensiones orientativas: fase 0 en torno a una semana, fase 1 entre una y dos, fases 2 y 3 alrededor de una cada una.

## 8. Pruebas y CI

- **`web/`:** Biome, `tsc --noEmit`, Vitest (componentes y el reductor de mensajes WS) y `pnpm build`.
- **e2e:**
  - Un `docker compose` de desarrollo con Mosquitto, los cuatro simuladores de `test/simulators`, el edge-node y el host.
  - Playwright corre contra ese stack, en local y en un job de CI.
- **Go:** el job de la matriz por módulo compila con `-tags noweb`. Un job aparte compila la imagen completa con la UI embebida y verifica que `/` sirva `index.html`.

## 9. Riesgos

- **Escrituras a planta desde un navegador.** Se mitiga con roles, confirmación, auditoría, solo métricas `writable` y validación de rangos también en el Edge.
- **Volumen de mensajes por el WebSocket.**
  - El host agrupa las actualizaciones (por ejemplo, un lote cada 250 ms).
  - La UI se suscribe solo a lo que muestra: hay que agregar un mensaje `SUBSCRIBE {node, device}` al WS en la fase 1.
- **Toolchain Node en el repo.** Queda aislado en `web/` y en una etapa de Docker; los módulos Go no lo necesitan.

## 10. Decisiones tomadas

1. **Autenticación:** usuarios locales (argon2id + sesión en cookie). OIDC queda como extensión.
2. **Escrituras en el MVP:** sí, con roles, confirmación, auditoría y solo métricas `writable`.
3. **Historial:** detrás de la interfaz `history.Store`, con retención configurable. BBolt es el valor por defecto (sin dependencias) y TimescaleDB está implementado (`history.backend: timescale`, `history.url`): hypertable, compresión de chunks antiguos y retención por chunks; sin la extensión usa PostgreSQL plano. Cambiar de uno a otro no toca la UI ni la API. Los datos no se migran: el historial nuevo empieza vacío en el backend nuevo.
4. **Nombre:** "Sparkplug Console", neutro y reemplazable desde la configuración (`web.title`).
5. **Idioma:** español por defecto e inglés, con `i18next`.

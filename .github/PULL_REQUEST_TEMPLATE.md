## Resumen

<!-- Describí brevemente qué cambia este PR. No enumeres archivos: explicá el resultado funcional o técnico. -->

## Problema / contexto

<!-- ¿Qué problema concreto existía o qué necesidad se busca resolver? ¿A quién o qué parte del sistema afectaba? -->

## Cómo lo resuelve

<!-- Explicá el enfoque elegido y cómo los cambios resuelven el problema. Mencioná decisiones relevantes y alternativas descartadas si aportan contexto. -->

## Tipo de cambio

- [ ] Feature / nueva capacidad
- [ ] Bug fix
- [ ] Refactor sin cambio funcional esperado
- [ ] Documentación
- [ ] Infraestructura / CI / configuración
- [ ] Cambio de base de datos o migración
- [ ] Otro: <!-- especificar -->

## Detalle para bug fixes

<!-- Completar cuando el PR corrige un bug. Si no aplica, escribir "No aplica". -->

**Comportamiento anterior / problema observado:**

**Causa identificada:**

**Corrección aplicada:**

**Test de regresión agregado o validación que evita que vuelva a ocurrir:**

## Alcance y decisiones técnicas

<!-- Componentes, capas, endpoints, nodos, estados o contratos afectados. Indicá explícitamente qué queda fuera del alcance. -->

## Cómo probarlo

<!-- Pasos reproducibles para validar el cambio. Incluí datos de prueba no sensibles. -->

1.
2.
3.

## Validaciones ejecutadas

- [ ] Tests unitarios
- [ ] Tests de integración
- [ ] Tests E2E / visuales (si aplica)
- [ ] Lint
- [ ] Typecheck / go vet / static analysis (según stack)
- [ ] Build
- [ ] Migraciones verificadas (si aplica)
- [ ] Validación manual completada

**Comandos ejecutados y resultado real:**

```text
<!-- Pegá comandos y resultados resumidos. No marques checks que no ejecutaste. -->
```

## Evidencia visual

<!-- Para cambios frontend, agregar capturas o GIFs de los estados relevantes. Si no aplica, escribir "No aplica". -->

## Seguridad, datos y operación

- **Permisos/autorización:** <!-- cambios o No aplica -->
- **Datos sensibles/secretos:** <!-- cómo se protegieron o No aplica -->
- **Migraciones/compatibilidad:** <!-- impacto y rollback o No aplica -->
- **Logs/observabilidad:** <!-- cambios relevantes o No aplica -->
- **Costos/servicios externos:** <!-- servicios y consumo posible o No aplica -->

## Riesgos, limitaciones y deuda técnica

<!-- Documentá lo que se conoce y queda pendiente. No ocultes limitaciones. -->

## Checklist del autor

- [ ] El cambio resuelve el problema descrito y cumple los criterios de aceptación.
- [ ] Revisé el diff completo y eliminé código muerto, logs temporales y archivos innecesarios.
- [ ] No agregué abstracciones ni dependencias injustificadas.
- [ ] Los errores y edge cases relevantes están contemplados.
- [ ] Los tests/checks aplicables fueron ejecutados y sus resultados son correctos.
- [ ] La documentación, contratos y migraciones están actualizados cuando corresponde.
- [ ] No incluí secretos, tokens ni datos reales sensibles.
- [ ] Los riesgos y elementos fuera de alcance están documentados.
- [ ] El título y los commits siguen la convención del repositorio.

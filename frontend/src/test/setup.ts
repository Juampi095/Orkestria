import { cleanup } from '@testing-library/react';
import { afterEach, vi } from 'vitest';
import { endSession } from '../api/session';

// Sin `globals: true` en Vitest, Testing Library no puede registrar su limpieza automática.
// Desmontamos explícitamente después de cada test para que el DOM no se filtre entre tests.
afterEach(() => {
  cleanup();
  // La sesión vive en un módulo: sin esto, un test empezaría con la del anterior.
  endSession('signed_out');
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';

// Sin `globals: true` en Vitest, Testing Library no puede registrar su limpieza automática.
// Desmontamos explícitamente después de cada test para que el DOM no se filtre entre tests.
afterEach(() => {
  cleanup();
});

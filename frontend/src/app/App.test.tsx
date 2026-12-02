import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { App } from './App';

// Smoke test: valida que el entorno de tests (Vitest + jsdom + Testing Library) funciona.
describe('App', () => {
  it('renders the product name as the main heading', () => {
    render(<App />);
    expect(screen.getByRole('heading', { level: 1, name: 'Orkestria' })).toBeDefined();
  });
});

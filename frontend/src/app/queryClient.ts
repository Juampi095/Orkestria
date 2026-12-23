import { QueryClient } from '@tanstack/react-query';
import { ApiError } from '../api/errors';

const MAX_RETRIES = 2;

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        // Un 4xx daría lo mismo otra vez; solo se reintentan fallas de red y del servidor.
        retry: (failures, error) =>
          failures < MAX_RETRIES &&
          !(error instanceof ApiError && error.status >= 400 && error.status < 500),
      },
    },
  });
}

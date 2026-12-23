import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client';
import { startSession } from '../../api/session';

export function useCurrentUser() {
  return useQuery({
    queryKey: ['me'],
    queryFn: ({ signal }) => unwrap(api.GET('/api/v1/auth/me', { signal })),
  });
}

export function useLogin() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (credentials: { email: string; password: string }) =>
      unwrap(api.POST('/api/v1/auth/login', { body: credentials })),
    onSuccess: (token) => {
      // Puede entrar otra persona en la misma pestaña: nada de la sesión anterior se reutiliza.
      queryClient.clear();
      startSession({ accessToken: token.access_token, expiresAt: token.expires_at });
    },
  });
}

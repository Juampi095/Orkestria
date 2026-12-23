import { isRouteErrorResponse, useRouteError } from 'react-router';

/** Unknown URLs and errors thrown while rendering. */
export function ErrorPage() {
  const error = useRouteError();
  const notFound = isRouteErrorResponse(error) && error.status === 404;
  return (
    <main className="notice">
      <h1>{notFound ? 'Page not found' : 'Something went wrong'}</h1>
      {/* Un enlace común recarga la app: después de una falla conviene partir de cero. */}
      <a href="/">Go to the home page</a>
    </main>
  );
}

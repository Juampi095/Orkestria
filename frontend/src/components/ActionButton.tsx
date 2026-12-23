import type { ComponentProps } from 'react';

interface ActionButtonProps extends Omit<ComponentProps<'button'>, 'disabled'> {
  unavailable: boolean;
}

/**
 * A button that can become unavailable while it has focus, such as during its own
 * request. With `disabled` the browser would drop the focus, and the keyboard user
 * would be sent back to the start of the page.
 */
export function ActionButton({
  unavailable,
  type = 'button',
  onClick,
  ...props
}: ActionButtonProps) {
  return (
    <button
      {...props}
      type={type}
      aria-disabled={unavailable}
      // Enter en un campo también pasa por acá: el navegador hace clic en el botón de envío.
      onClick={unavailable ? (event) => event.preventDefault() : onClick}
    />
  );
}

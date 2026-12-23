import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import styles from './Dialog.module.css';

interface DialogProps {
  title: string;
  /** Escape. The dialog stays open until the parent unmounts it. */
  onCancel: () => void;
  children: ReactNode;
}

/** Modal dialog, open while it is mounted. The browser handles focus and Escape. */
export function Dialog({ title, onCancel, children }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    // Cerrarlo devuelve el foco a donde estaba, pero solo si el nodo sigue en el DOM.
    // Por eso no es useEffect: su limpieza corre cuando React ya lo quitó.
    return () => dialog?.close();
  }, []);

  return (
    <dialog
      ref={ref}
      className={styles.dialog}
      aria-labelledby={titleId}
      onCancel={(event) => {
        event.preventDefault();
        onCancel();
      }}
      // Un segundo Escape lo cierra aunque se haya cancelado el evento. Si sigue
      // montado es porque no se podía cerrar todavía (por ejemplo, un pedido en curso).
      onClose={({ currentTarget }) => {
        if (!currentTarget.open) currentTarget.showModal();
      }}
    >
      <h2 id={titleId}>{title}</h2>
      {children}
    </dialog>
  );
}

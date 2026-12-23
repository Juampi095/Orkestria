import styles from './ExecutionStatusBadge.module.css';
import { STATUS_LABELS } from './statusLabels';

export function ExecutionStatusBadge({ status }: { status: keyof typeof STATUS_LABELS }) {
  return (
    <span className={styles.badge} data-status={status}>
      {STATUS_LABELS[status]}
    </span>
  );
}

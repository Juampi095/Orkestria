import type { Workflow } from './queries';
import styles from './StatusBadge.module.css';

const LABELS: Record<Workflow['status'], string> = {
  DRAFT: 'Draft',
  ACTIVE: 'Active',
  PAUSED: 'Paused',
  ARCHIVED: 'Archived',
};

export function StatusBadge({ status }: { status: Workflow['status'] }) {
  return (
    <span className={styles.badge} data-status={status}>
      {LABELS[status]}
    </span>
  );
}

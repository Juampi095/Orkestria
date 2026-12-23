import type { NodeType } from '../nodeCatalog';
import { ConditionForm } from './ConditionForm';
import styles from './config.module.css';
import { parseConditionConfig, parseHttpConfig, parseTransformConfig } from './configs';
import { HttpForm } from './HttpForm';
import { NamedExpressionsField } from './NamedExpressionsField';

type RawConfig = Record<string, unknown>;

interface ConfigFormProps {
  nodeType: NodeType;
  config: RawConfig;
  readOnly: boolean;
  onChange: (config: RawConfig) => void;
}

export function ConfigForm({ nodeType, config, readOnly, onChange }: ConfigFormProps) {
  // Los triggers no se configuran.
  if (nodeType.startsWith('trigger.') && Object.keys(config).length === 0) return null;

  return (
    <fieldset className={styles.form} disabled={readOnly}>
      <legend>Configuration</legend>
      {renderForm(nodeType, config, onChange) ?? (
        <>
          <p className="muted">This configuration cannot be edited here.</p>
          <pre>{JSON.stringify(config, null, 2)}</pre>
        </>
      )}
    </fieldset>
  );
}

function renderForm(nodeType: NodeType, raw: RawConfig, onChange: (config: RawConfig) => void) {
  switch (nodeType) {
    case 'action.http': {
      const config = parseHttpConfig(raw);
      return config && <HttpForm config={config} onChange={(next) => onChange({ ...next })} />;
    }
    case 'logic.condition': {
      const config = parseConditionConfig(raw);
      return config && <ConditionForm config={config} onChange={(next) => onChange({ ...next })} />;
    }
    case 'data.transform': {
      const config = parseTransformConfig(raw);
      return (
        config && (
          <NamedExpressionsField
            itemLabel="field"
            namePrefix="field_"
            value={config.fields}
            onChange={(fields) => onChange({ fields })}
          />
        )
      );
    }
    default:
      return null;
  }
}

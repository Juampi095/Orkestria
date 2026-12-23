import { OPERATORS, withOperator, type ConditionConfig } from './configs';
import { EMPTY_LITERAL, EMPTY_REFERENCE } from './expression';
import { ExpressionField } from './ExpressionField';

interface ConditionFormProps {
  config: ConditionConfig;
  onChange: (config: ConditionConfig) => void;
}

export function ConditionForm({ config, onChange }: ConditionFormProps) {
  const { left = EMPTY_REFERENCE, operator, right = EMPTY_LITERAL } = config;
  return (
    <>
      <ExpressionField
        label="If"
        value={left}
        onChange={(next) => onChange({ ...config, left: next })}
      />
      <select
        aria-label="Comparison"
        value={operator}
        onChange={(event) => onChange(withOperator(config, event.target.value))}
      >
        {Object.entries(OPERATORS).map(([id, { label }]) => (
          <option key={id} value={id}>
            {label}
          </option>
        ))}
      </select>
      {OPERATORS[operator]?.needsRight && (
        <ExpressionField
          label="Compared to"
          value={right}
          onChange={(next) => onChange({ ...config, right: next })}
        />
      )}
    </>
  );
}

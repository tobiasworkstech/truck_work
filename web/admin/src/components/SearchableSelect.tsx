import { useEffect, useId, useMemo, useState } from 'react';
import type { CSSProperties } from 'react';

export interface SearchableSelectOption {
  value: string;
  label: string;
}

interface SearchableSelectProps {
  value: string;
  options: SearchableSelectOption[];
  onChange: (value: string) => void;
  placeholder?: string;
  required?: boolean;
  disabled?: boolean;
  style?: CSSProperties;
}

export function SearchableSelect({
  value,
  options,
  onChange,
  placeholder = 'Start typing...',
  required = false,
  disabled = false,
  style,
}: SearchableSelectProps) {
  const id = useId();
  const selectedLabel = useMemo(
    () => options.find((option) => option.value === value)?.label || '',
    [options, value],
  );
  const [text, setText] = useState(selectedLabel);

  useEffect(() => {
    setText(selectedLabel);
  }, [selectedLabel]);

  function commit(nextText: string) {
    const normalized = nextText.trim().toLowerCase();
    const match = options.find(
      (option) =>
        option.label.toLowerCase() === normalized ||
        option.value.toLowerCase() === normalized,
    );

    if (!nextText.trim()) {
      onChange('');
      return;
    }
    if (match) {
      onChange(match.value);
    }
  }

  return (
    <>
      <input
        list={id}
        value={text}
        onFocus={() => {
          setText('');
        }}
        onChange={(event) => {
          const nextText = event.target.value;
          setText(nextText);
          commit(nextText);
        }}
        onBlur={() => {
          const normalized = text.trim().toLowerCase();
          const hasMatch = options.some(
            (option) =>
              option.label.toLowerCase() === normalized ||
              option.value.toLowerCase() === normalized,
          );
          if (!hasMatch) setText(selectedLabel);
        }}
        placeholder={placeholder}
        required={required}
        disabled={disabled}
        style={style}
        role="combobox"
        aria-autocomplete="list"
      />
      <datalist id={id}>
        {options.map((option) => (
          <option key={option.value} value={option.label} />
        ))}
      </datalist>
    </>
  );
}

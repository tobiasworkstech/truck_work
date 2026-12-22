import { useEffect, useState } from 'react';
import {
  AppearanceTheme,
  applyAppearanceTheme,
  getAppearanceTheme,
  setAppearanceTheme,
} from '../appearance';

const OPTIONS: Array<{ value: AppearanceTheme; label: string; icon: string; description: string }> = [
  { value: 'light', label: 'Light', icon: '☼', description: 'Bright interface for daytime work.' },
  { value: 'dark', label: 'Dark', icon: '☾', description: 'Low-glare interface for evening review.' },
  { value: 'system', label: 'System', icon: '▣', description: 'Match this device automatically.' },
];

export function Appearance() {
  const [theme, setTheme] = useState<AppearanceTheme>(() => getAppearanceTheme());

  useEffect(() => {
    applyAppearanceTheme(theme);
  }, [theme]);

  return (
    <div className="appearance-page">
      <h1>Theme</h1>

      <section className="appearance-card">
        <div>
          <h2>Theme</h2>
          <p>Use light, dark, or match your system.</p>
        </div>

        <div className="theme-options" role="radiogroup" aria-label="Theme">
          {OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              className={`theme-option ${theme === option.value ? 'active' : ''}`}
              aria-pressed={theme === option.value}
              title={option.description}
              onClick={() => {
                setTheme(option.value);
                setAppearanceTheme(option.value);
              }}
            >
              <span aria-hidden>{option.icon}</span>
              {option.label}
            </button>
          ))}
        </div>
      </section>
    </div>
  );
}

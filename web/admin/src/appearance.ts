export type AppearanceTheme = 'light' | 'dark' | 'system';

const STORAGE_KEY = 'truckwork.appearance.theme';

function systemTheme(): 'light' | 'dark' {
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function getAppearanceTheme(): AppearanceTheme {
  const saved = localStorage.getItem(STORAGE_KEY);
  return saved === 'light' || saved === 'dark' || saved === 'system' ? saved : 'system';
}

export function applyAppearanceTheme(theme: AppearanceTheme) {
  const resolved = theme === 'system' ? systemTheme() : theme;
  document.documentElement.dataset.theme = resolved;
  document.documentElement.dataset.themePreference = theme;
  document.documentElement.style.colorScheme = resolved;
}

export function setAppearanceTheme(theme: AppearanceTheme) {
  localStorage.setItem(STORAGE_KEY, theme);
  applyAppearanceTheme(theme);
  window.dispatchEvent(new CustomEvent('truckwork:appearance', { detail: theme }));
}

export function initAppearanceTheme() {
  applyAppearanceTheme(getAppearanceTheme());
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (getAppearanceTheme() === 'system') applyAppearanceTheme('system');
  });
}

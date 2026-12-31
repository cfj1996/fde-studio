import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { enUS, type TranslationKey } from './locales/en-US';
import { zhCN } from './locales/zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type { TranslationKey };
export type TranslationParams = Record<string, string | number>;

export const LOCALE_STORAGE_KEY = 'fde.locale';
export const DEFAULT_LOCALE: Locale = 'zh-CN';

const DICTS: Record<Locale, Record<TranslationKey, string>> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

function isValidLocale(value: unknown): value is Locale {
  return value === 'zh-CN' || value === 'en-US';
}

function readStoredLocale(): Locale {
  try {
    const raw = globalThis.localStorage?.getItem(LOCALE_STORAGE_KEY);
    if (isValidLocale(raw)) {
      return raw;
    }
  } catch {
    // Ignore storage access errors
  }
  return DEFAULT_LOCALE;
}

function writeStoredLocale(locale: Locale): void {
  try {
    globalThis.localStorage?.setItem(LOCALE_STORAGE_KEY, locale);
  } catch {
    // Ignore storage access errors
  }
}

let moduleLocale: Locale = readStoredLocale();

export function setActiveLocale(locale: Locale): void {
  moduleLocale = locale;
  writeStoredLocale(locale);
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale;
  }
}

export function getActiveLocale(): Locale {
  return moduleLocale;
}

function interpolate(template: string, params?: TranslationParams): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, key: string) => {
    if (Object.prototype.hasOwnProperty.call(params, key)) {
      return String(params[key]);
    }
    return match;
  });
}

export function t(
  key: TranslationKey,
  params?: TranslationParams,
  locale?: Locale,
): string {
  const active = locale ?? moduleLocale;
  const template = DICTS[active]?.[key] ?? DICTS['en-US'][key] ?? key;
  return interpolate(template, params);
}

interface I18nContextValue {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  toggleLocale: () => void;
  t: (key: TranslationKey, params?: TranslationParams) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export interface I18nProviderProps {
  children: ReactNode;
  defaultLocale?: Locale;
}

export function I18nProvider({ children, defaultLocale }: I18nProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    const initial = defaultLocale ?? readStoredLocale();
    moduleLocale = initial;
    return initial;
  });

  useEffect(() => {
    moduleLocale = locale;
    writeStoredLocale(locale);
    if (typeof document !== 'undefined') {
      document.documentElement.lang = locale;
    }
  }, [locale]);

  const setLocale = useCallback((next: Locale) => {
    moduleLocale = next;
    writeStoredLocale(next);
    setLocaleState(next);
  }, []);

  const toggleLocale = useCallback(() => {
    setLocaleState((prev) => {
      const next: Locale = prev === 'zh-CN' ? 'en-US' : 'zh-CN';
      moduleLocale = next;
      writeStoredLocale(next);
      return next;
    });
  }, []);

  const translate = useCallback(
    (key: TranslationKey, params?: TranslationParams) => t(key, params, locale),
    [locale],
  );

  const value = useMemo<I18nContextValue>(
    () => ({
      locale,
      setLocale,
      toggleLocale,
      t: translate,
    }),
    [locale, setLocale, toggleLocale, translate],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

const FALLBACK_I18N: Record<Locale, I18nContextValue> = {
  'zh-CN': {
    locale: 'zh-CN',
    setLocale: setActiveLocale,
    toggleLocale: () => setActiveLocale('en-US'),
    t: (key, params) => t(key, params, 'zh-CN'),
  },
  'en-US': {
    locale: 'en-US',
    setLocale: setActiveLocale,
    toggleLocale: () => setActiveLocale('zh-CN'),
    t: (key, params) => t(key, params, 'en-US'),
  },
};

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (ctx) return ctx;

  // Fallback for standalone component rendering without provider (stable reference per locale)
  const active = readStoredLocale();
  moduleLocale = active;
  return FALLBACK_I18N[active];
}

export function LanguageSwitcher({ className }: { className?: string }) {
  const { locale, setLocale, t: tr } = useI18n();

  return (
    <div
      className={`lang-switcher ${className ?? ''}`.trim()}
      role="group"
      aria-label={tr('common.lang.switchAria')}
      data-testid="language-switcher"
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        border: '1px solid var(--border-strong)',
        borderRadius: 'var(--radius-sm)',
        overflow: 'hidden',
        background: 'var(--bg-subtle)',
      }}
    >
      <button
        type="button"
        onClick={() => setLocale('zh-CN')}
        aria-pressed={locale === 'zh-CN'}
        data-testid="lang-switch-zh"
        style={{
          border: 0,
          padding: '4px 8px',
          fontSize: 12,
          fontWeight: locale === 'zh-CN' ? 600 : 500,
          cursor: 'pointer',
          background: locale === 'zh-CN' ? 'var(--accent-primary)' : 'transparent',
          color: locale === 'zh-CN' ? '#ffffff' : 'var(--text-secondary)',
        }}
      >
        {tr('common.lang.zh')}
      </button>
      <button
        type="button"
        onClick={() => setLocale('en-US')}
        aria-pressed={locale === 'en-US'}
        data-testid="lang-switch-en"
        style={{
          border: 0,
          borderLeft: '1px solid var(--border-strong)',
          padding: '4px 8px',
          fontSize: 12,
          fontWeight: locale === 'en-US' ? 600 : 500,
          cursor: 'pointer',
          background: locale === 'en-US' ? 'var(--accent-primary)' : 'transparent',
          color: locale === 'en-US' ? '#ffffff' : 'var(--text-secondary)',
        }}
      >
        {tr('common.lang.en')}
      </button>
    </div>
  );
}

import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { enUS, type LocaleMessages, type TranslationKey } from './locales/en-US';
import { zhCN } from './locales/zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type { TranslationKey };

export const LOCALE_STORAGE_KEY = 'fde.locale';
const DEFAULT_LOCALE: Locale = 'zh-CN';

const MESSAGES: Record<Locale, LocaleMessages> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

function readStoredLocale(): Locale {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      const saved = window.localStorage.getItem(LOCALE_STORAGE_KEY);
      if (saved === 'zh-CN' || saved === 'en-US') {
        return saved;
      }
    }
  } catch {
    // Ignore storage access errors
  }
  return DEFAULT_LOCALE;
}

function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, key: string) => {
    const val = params[key];
    return val !== undefined ? String(val) : match;
  });
}

let currentLocale: Locale = readStoredLocale();

export function setLocale(next: Locale): void {
  currentLocale = next;
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, next);
    }
  } catch {
    // Ignore storage access errors
  }
}

export function t(
  key: TranslationKey,
  params?: Record<string, string | number>,
  locale: Locale = currentLocale,
): string {
  const dict = MESSAGES[locale] ?? MESSAGES[DEFAULT_LOCALE];
  const template = dict[key] ?? enUS[key] ?? key;
  return interpolate(template, params);
}

export interface I18nContextValue {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: (key: TranslationKey, params?: Record<string, string | number>) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export const I18nProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [locale, setLocaleState] = useState<Locale>(() => readStoredLocale());

  const setLocale = useCallback((next: Locale) => {
    currentLocale = next;
    setLocaleState(next);
    try {
      if (typeof window !== 'undefined' && window.localStorage) {
        window.localStorage.setItem(LOCALE_STORAGE_KEY, next);
      }
    } catch {
      // Ignore storage access errors
    }
  }, []);

  useEffect(() => {
    currentLocale = locale;
  }, [locale]);

  const translate = useCallback(
    (key: TranslationKey, params?: Record<string, string | number>) => t(key, params, locale),
    [locale],
  );

  const value = useMemo<I18nContextValue>(
    () => ({ locale, setLocale, t: translate }),
    [locale, setLocale, translate],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
};

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (ctx) return ctx;
  // Safe fallback when a component is rendered in tests outside I18nProvider
  return {
    locale: currentLocale,
    setLocale: (next: Locale) => {
      currentLocale = next;
      try {
        if (typeof window !== 'undefined' && window.localStorage) {
          window.localStorage.setItem(LOCALE_STORAGE_KEY, next);
        }
      } catch {
        // Ignore storage access errors
      }
    },
    t: (key: TranslationKey, params?: Record<string, string | number>) =>
      t(key, params, currentLocale),
  };
}

export const LanguageSwitcher: React.FC<{ className?: string }> = ({ className }) => {
  const { locale, setLocale, t } = useI18n();
  return (
    <div
      className={className}
      data-testid="language-switcher"
      role="group"
      aria-label={t('common.lang.switchAria')}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        border: '1px solid var(--border)',
        borderRadius: 6,
        overflow: 'hidden',
        flexShrink: 0,
      }}
    >
      <button
        type="button"
        data-testid="lang-switch-zh-CN"
        onClick={() => setLocale('zh-CN')}
        aria-pressed={locale === 'zh-CN'}
        style={{
          padding: '4px 8px',
          fontSize: 11,
          fontWeight: locale === 'zh-CN' ? 700 : 500,
          border: 'none',
          borderRadius: 0,
          cursor: 'pointer',
          background: locale === 'zh-CN' ? 'var(--primary)' : 'transparent',
          color: locale === 'zh-CN' ? '#fff' : 'var(--muted)',
        }}
      >
        {t('common.lang.zh')}
      </button>
      <button
        type="button"
        data-testid="lang-switch-en-US"
        onClick={() => setLocale('en-US')}
        aria-pressed={locale === 'en-US'}
        style={{
          padding: '4px 8px',
          fontSize: 11,
          fontWeight: locale === 'en-US' ? 700 : 500,
          border: 'none',
          borderLeft: '1px solid var(--border)',
          borderRadius: 0,
          cursor: 'pointer',
          background: locale === 'en-US' ? 'var(--primary)' : 'transparent',
          color: locale === 'en-US' ? '#fff' : 'var(--muted)',
        }}
      >
        {t('common.lang.en')}
      </button>
    </div>
  );
};

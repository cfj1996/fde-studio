import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import zhCN, { type LocaleMessages, type MessageKey } from './locales/zh-CN';
import enUS from './locales/en-US';

export type Locale = 'zh-CN' | 'en-US';
export type { MessageKey };

const STORAGE_KEY = 'fde.locale';
const DEFAULT_LOCALE: Locale = 'zh-CN';

const MESSAGES: Record<Locale, LocaleMessages> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

function isValidLocale(value: unknown): value is Locale {
  return value === 'zh-CN' || value === 'en-US';
}

function readStoredLocale(): Locale {
  if (typeof window === 'undefined') return DEFAULT_LOCALE;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    return isValidLocale(raw) ? raw : DEFAULT_LOCALE;
  } catch {
    return DEFAULT_LOCALE;
  }
}

function writeStoredLocale(locale: Locale): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(STORAGE_KEY, locale);
  } catch {
    // Ignore storage quota or sandbox restrictions
  }
}

let moduleLocale: Locale = readStoredLocale();
const localeListeners = new Set<(locale: Locale) => void>();

function notifyListeners(next: Locale): void {
  localeListeners.forEach((listener) => listener(next));
}

function setModuleLocale(next: Locale): void {
  if (moduleLocale !== next) {
    moduleLocale = next;
    writeStoredLocale(next);
    notifyListeners(next);
  } else {
    writeStoredLocale(next);
  }
}

function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, key: string) => {
    return key in params ? String(params[key]) : match;
  });
}

function translateForLocale(
  locale: Locale,
  key: MessageKey | string,
  params?: Record<string, string | number>,
): string {
  const dict = MESSAGES[locale] ?? MESSAGES[DEFAULT_LOCALE];
  const fallbackDict = MESSAGES[DEFAULT_LOCALE];
  const template =
    (dict as Record<string, string>)[key] ??
    (fallbackDict as Record<string, string>)[key] ??
    (MESSAGES['en-US'] as Record<string, string>)[key] ??
    key;
  return interpolate(template, params);
}

/**
 * Standalone translation function using the current module-level locale
 * (read from localStorage key `'fde.locale'`, defaulting to `'zh-CN'`).
 */
export function t(key: MessageKey | string, params?: Record<string, string | number>): string {
  const current = readStoredLocale();
  if (current !== moduleLocale) {
    moduleLocale = current;
  }
  return translateForLocale(moduleLocale, key, params);
}

export interface I18nContextValue {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: (key: MessageKey | string, params?: Record<string, string | number>) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export interface I18nProviderProps {
  children: React.ReactNode;
  initialLocale?: Locale;
}

export function I18nProvider({ children, initialLocale }: I18nProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    if (initialLocale && isValidLocale(initialLocale)) {
      moduleLocale = initialLocale;
      writeStoredLocale(initialLocale);
      return initialLocale;
    }
    return readStoredLocale();
  });

  const setLocale = useCallback((next: Locale) => {
    setModuleLocale(next);
    setLocaleState(next);
  }, []);

  useEffect(() => {
    const sync = (next: Locale) => setLocaleState(next);
    localeListeners.add(sync);

    const onStorage = (event: StorageEvent) => {
      if (event.key === STORAGE_KEY && isValidLocale(event.newValue)) {
        moduleLocale = event.newValue;
        setLocaleState(event.newValue);
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      localeListeners.delete(sync);
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  const translate = useCallback(
    (key: MessageKey | string, params?: Record<string, string | number>) =>
      translateForLocale(locale, key, params),
    [locale],
  );

  const value = useMemo<I18nContextValue>(
    () => ({ locale, setLocale, t: translate }),
    [locale, setLocale, translate],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

/**
 * React hook for accessing locale, setLocale, and t().
 * Safe to call even when a host app (e.g. studio/ or agent-web/) does not wrap
 * components with @fde-studio/ui's I18nProvider — falls back to module-level locale
 * read from localStorage key `'fde.locale'` (default `'zh-CN'`).
 */
export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  const [fallbackLocale, setFallbackLocale] = useState<Locale>(() => readStoredLocale());

  useEffect(() => {
    if (ctx) return;
    const sync = (next: Locale) => setFallbackLocale(next);
    localeListeners.add(sync);

    const onStorage = (event: StorageEvent) => {
      if (event.key === STORAGE_KEY && isValidLocale(event.newValue)) {
        moduleLocale = event.newValue;
        setFallbackLocale(event.newValue);
      }
    };
    if (typeof window !== 'undefined') {
      window.addEventListener('storage', onStorage);
    }
    return () => {
      localeListeners.delete(sync);
      if (typeof window !== 'undefined') {
        window.removeEventListener('storage', onStorage);
      }
    };
  }, [ctx]);

  const fallbackSetLocale = useCallback((next: Locale) => {
    setModuleLocale(next);
    setFallbackLocale(next);
  }, []);

  const fallbackTranslate = useCallback(
    (key: MessageKey | string, params?: Record<string, string | number>) => {
      const live = readStoredLocale();
      return translateForLocale(live !== fallbackLocale ? live : fallbackLocale, key, params);
    },
    [fallbackLocale],
  );

  if (ctx) return ctx;
  return {
    locale: fallbackLocale,
    setLocale: fallbackSetLocale,
    t: fallbackTranslate,
  };
}

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { enUS } from './locales/en-US';
import { zhCN, type TranslationKey } from './locales/zh-CN';

export type Locale = 'zh-CN' | 'en-US';
export type { TranslationKey };

export const LOCALE_STORAGE_KEY = 'fde.locale';
const DEFAULT_LOCALE: Locale = 'zh-CN';

const CATALOGS: Record<Locale, Record<TranslationKey, string>> = {
  'zh-CN': zhCN,
  'en-US': enUS,
};

function isLocale(value: string | null | undefined): value is Locale {
  return value === 'zh-CN' || value === 'en-US';
}

function readStoredLocale(): Locale {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      const stored = window.localStorage.getItem(LOCALE_STORAGE_KEY);
      if (isLocale(stored)) {
        return stored;
      }
    }
  } catch {
    // Ignore storage access errors
  }
  return DEFAULT_LOCALE;
}

function writeStoredLocale(locale: Locale): void {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, locale);
    }
  } catch {
    // Ignore storage access errors
  }
}

let currentLocale: Locale = readStoredLocale();

export function interpolate(
  template: string,
  params?: Record<string, string | number>,
): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, key: string) => {
    const val = params[key];
    return val === undefined ? match : String(val);
  });
}

export function t(
  key: TranslationKey,
  params?: Record<string, string | number>,
  localeOverride?: Locale,
): string {
  const active = localeOverride ?? currentLocale;
  const template = CATALOGS[active]?.[key] ?? CATALOGS['zh-CN'][key] ?? key;
  return interpolate(template, params);
}

export interface I18nContextValue {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: (key: TranslationKey, params?: Record<string, string | number>) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export interface I18nProviderProps {
  children: ReactNode;
  initialLocale?: Locale;
}

export function I18nProvider({ children, initialLocale }: I18nProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    const resolved = initialLocale ?? readStoredLocale();
    currentLocale = resolved;
    return resolved;
  });

  useEffect(() => {
    currentLocale = locale;
    writeStoredLocale(locale);
    if (typeof document !== 'undefined') {
      document.documentElement.lang = locale;
    }
  }, [locale]);

  const setLocale = useCallback((next: Locale) => {
    currentLocale = next;
    writeStoredLocale(next);
    setLocaleState(next);
  }, []);

  const translate = useCallback(
    (key: TranslationKey, params?: Record<string, string | number>) =>
      t(key, params, locale),
    [locale],
  );

  const value = useMemo<I18nContextValue>(
    () => ({
      locale,
      setLocale,
      t: translate,
    }),
    [locale, setLocale, translate],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

function setModuleLocale(next: Locale): void {
  currentLocale = next;
  writeStoredLocale(next);
}

const fallbackTranslate = (
  key: TranslationKey,
  params?: Record<string, string | number>,
): string => t(key, params, currentLocale);

const FALLBACK_I18N_VALUE: I18nContextValue = {
  get locale() {
    return currentLocale;
  },
  setLocale: setModuleLocale,
  t: fallbackTranslate,
};

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (ctx) {
    return ctx;
  }
  return FALLBACK_I18N_VALUE;
}

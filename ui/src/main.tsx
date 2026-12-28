import React from 'react';
import ReactDOM from 'react-dom/client';
import './styles/tokens.css';
import { I18nProvider } from './i18n';
import { FdeWorkspaceApp } from './app/FdeWorkspaceApp';

const rootEl = document.getElementById('root');
if (rootEl) {
  ReactDOM.createRoot(rootEl).render(
    <React.StrictMode>
      <I18nProvider>
        <FdeWorkspaceApp />
      </I18nProvider>
    </React.StrictMode>,
  );
}

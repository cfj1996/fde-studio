import React from 'react';
import ReactDOM from 'react-dom/client';
import './styles/tokens.css';
import { FdeWorkspaceApp } from './app/FdeWorkspaceApp';

const rootEl = document.getElementById('root');
if (rootEl) {
  ReactDOM.createRoot(rootEl).render(
    <React.StrictMode>
      <FdeWorkspaceApp />
    </React.StrictMode>,
  );
}

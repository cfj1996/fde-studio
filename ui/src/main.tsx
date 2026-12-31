import React from 'react';
import ReactDOM from 'react-dom/client';
import './styles/tokens.css';
import { HostedA2UIPage } from './hosted/HostedA2UIPage';

const rootEl = document.getElementById('root');
if (rootEl) {
  ReactDOM.createRoot(rootEl).render(
    <React.StrictMode>
      <HostedA2UIPage />
    </React.StrictMode>,
  );
}

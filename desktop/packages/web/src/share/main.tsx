import React from 'react';
import ReactDOM from 'react-dom/client';
import { SharePage } from './SharePage.js';
import '../styles.css';

const rootEl = document.getElementById('root');
if (rootEl) {
  ReactDOM.createRoot(rootEl).render(
    <React.StrictMode>
      <SharePage />
    </React.StrictMode>,
  );
}

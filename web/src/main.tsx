import React from 'react';
import ReactDOM from 'react-dom/client';
import App from './App';
import { AppBrowserProvider } from './components/AppBrowser';
import { ErrorBoundary } from './components/ErrorBoundary';
import './index.css';

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ErrorBoundary>
      <AppBrowserProvider>
        <App />
      </AppBrowserProvider>
    </ErrorBoundary>
  </React.StrictMode>,
);

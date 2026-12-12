export {};

declare global {
  interface Window {
    mullion?: {
      window: {
        minimise: () => void;
        toggleMaximise: () => void;
        close: () => void;
      };
      shellReady: () => void;
      ready: () => void;
    };
  }
}

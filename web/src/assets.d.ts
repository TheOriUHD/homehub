/// <reference types="vite/client" />

declare module "*?url" {
  const url: string;
  export default url;
}

// A stylesheet loaded on demand (main.tsx, the glass look).
declare module "*.css";

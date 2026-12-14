/// <reference types="vite/client" />

declare module "*.vue" {
  import type { DefineComponent } from "vue";
  const component: DefineComponent<
    Record<string, unknown>,
    Record<string, unknown>,
    any
  >;
  export default component;
}

interface ImportMetaEnv {
  readonly VITE_ONNX_WASM_PATHS?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}

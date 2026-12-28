/** Globals the smoke's page modules share through `window`. */
interface Window {
  /** Config the smoke gives the page. */
  __OV_BENCH__?: import('./fake-backend').BenchConfig;
  /** `importShared` is added to it in the loader's module (bench/app/harness-plugins.mjs). */
  __ovBench?: object;
}

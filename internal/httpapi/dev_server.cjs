// Loaded only inside the workspace, never by the API process.
const fs = require("fs");
const os = require("os");
const cores = os.cpus();
os.cpus = () => cores.slice(0, 2);
const path = require("path");
const local = require("module").createRequire(path.resolve("package.json"));
const webpack = local("webpack");
const DevServer = local("webpack-dev-server");
const config = local("./webpack.config.development.js");
const port = Number(process.env.LF_PORT);
const file = process.env.LF_STATE;
function report(status, hash = "", diagnostic) {
  fs.writeFileSync(file + ".tmp", JSON.stringify({ status, hash, diagnostic }));
  fs.renameSync(file + ".tmp", file);
}
config.mode = "development";
const opts = {
  ...config.devServer,
  host: "127.0.0.1",
  port,
  open: false,
  https: false,
  hot: false,
  inline: false,
  liveReload: false,
  disableHostCheck: false,
  allowedHosts: ["localhost", "127.0.0.1"],
  watchOptions: {
    ...config.devServer?.watchOptions,
    poll: 900,
    ignored: /node_modules/,
  },
};
config.devServer = opts;
config.watchOptions = opts.watchOptions;
// Keep the loader outside the checkout, including on protected branches.
if (port === 8085 || port === 8090) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "lf-preview-"));
  const loader = path.join(dir, "login.cjs");
  fs.writeFileSync(loader, previewLoaderSource, { mode: 0o600 });
  process.on("exit", () => fs.rmSync(dir, { recursive: true, force: true }));
  const utils = path.resolve("src/utils/utils.js");
  const request = path.resolve("src/utils/request.js");
  config.module.rules.unshift({
    enforce: "pre",
    test: (resource) => resource === utils || (port === 8090 && resource === request),
    loader,
  });
}
const compiler = webpack(config);
compiler.hooks.invalid.tap("LoopForge", () => report("building"));
compiler.hooks.done.tap("LoopForge", (stats) => {
  if (stats.hasErrors()) {
    const details = stats.toString({ all: false, errors: true, colors: false });
    console.error(details);
    report("error", "", details.slice(0, 4096));
  } else {
    console.log("Compiled", stats.hash);
    report("ready", stats.hash);
  }
});
new DevServer(compiler, opts).listen(port, "127.0.0.1", (err) => {
  if (err) throw err;
});

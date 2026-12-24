import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const distDir = path.join(__dirname, "dist");
const mockFile = path.join(__dirname, "dev-mock.js");
const portArg = process.argv.find((a) => a.startsWith("--port="));
const port = Number(portArg ? portArg.split("=")[1] : process.env.PORT || 4173);
const host = "127.0.0.1";

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".ico": "image/x-icon",
};

const server = http.createServer((req, res) => {
  const urlObj = new URL(req.url || "/", `http://${host}:${port}`);
  const pathname = decodeURIComponent(urlObj.pathname);

  if (pathname === "/__dev_mock.js") {
    try {
      const data = fs.readFileSync(mockFile, "utf-8");
      res.writeHead(200, {
        "Content-Type": "application/javascript; charset=utf-8",
        "Cache-Control": "no-store",
      });
      res.end(data);
    } catch (err) {
      res.writeHead(500, { "Content-Type": "text/plain; charset=utf-8" });
      res.end("Failed to read dev-mock.js: " + err.message);
    }
    return;
  }

  let relPath = pathname === "/" ? "index.html" : pathname.replace(/^\/+/, "");
  const fullPath = path.resolve(distDir, relPath);
  if (!fullPath.startsWith(distDir)) {
    res.writeHead(403, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("Forbidden");
    return;
  }

  if (!fs.existsSync(fullPath) || fs.statSync(fullPath).isDirectory()) {
    res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("Not Found: " + relPath);
    return;
  }

  const ext = path.extname(fullPath).toLowerCase();
  const mime = MIME[ext] || "application/octet-stream";

  if (relPath === "index.html") {
    let html = fs.readFileSync(fullPath, "utf-8");
    const injectTag = '<script src="/__dev_mock.js"></script>\n  <script src="./app.js"></script>';
    if (html.includes('<script src="./app.js"></script>')) {
      html = html.replace('<script src="./app.js"></script>', injectTag);
    } else {
      html = html.replace("</body>", '<script src="/__dev_mock.js"></script>\n</body>');
    }
    res.writeHead(200, {
      "Content-Type": mime,
      "Cache-Control": "no-store",
    });
    res.end(html);
    return;
  }

  res.writeHead(200, {
    "Content-Type": mime,
    "Cache-Control": "no-store",
  });
  fs.createReadStream(fullPath).pipe(res);
});

server.on("error", (err) => {
  if (err && err.code === "EADDRINUSE") {
    console.error(`[UI Preview] Port ${port} is already in use. Open http://${host}:${port}/ or pass --port=4174.`);
    process.exit(1);
  }
  console.error("[UI Preview] Server error:", err);
  process.exit(1);
});

server.listen(port, host, () => {
  console.log(`[UI Preview] Serving frontend/dist with Dev Mock at http://${host}:${port}/`);
  console.log("[UI Preview] Production files in frontend/dist/ are NOT modified. Press Ctrl+C to stop.");
});

for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => {
    server.close(() => process.exit(0));
  });
}

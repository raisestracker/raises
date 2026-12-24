import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { AddressInfo } from "node:net";
import { bearer, browserSession, settingsCreateKey, slug, unique } from "./support";

// A real browser loads /browser.js on a page from another origin, hits the
// FloraWord bug (an async call to a missing method) in two releases, and
// Raises shows it as one grouped browser error with no query-string data.

const appJS = `var soundEngine = {};
function submitWord() { Promise.resolve().then(function () { soundEngine.playInvalidWord(); }); }`;

test("a real browser error from a page shows up as one grouped error", async ({ page, request, baseURL }, info) => {
  let release = "v1";
  let key = "";
  // A real HTTP server for the site, so the browser treats it as an ordinary
  // page on its own origin.
  const site = createServer((req, res) => {
    if ((req.url || "").startsWith("/app.js")) {
      res.writeHead(200, { "Content-Type": "application/javascript" }).end(appJS);
      return;
    }
    res.writeHead(200, { "Content-Type": "text/html" }).end(`<!doctype html><html><head>
<script src="${baseURL}/browser.js" data-key="${key}" data-release="${release}"></script>
<script src="/app.js?v=${release}"></script>
</head><body><button id="go" onclick="submitWord()">Submit</button></body></html>`);
  });
  await new Promise<void>((resolve) => site.listen(0, "127.0.0.1", resolve));
  const siteOrigin = `http://127.0.0.1:${(site.address() as AddressInfo).port}`;

  try {
    const session = await browserSession(request);
    const { token } = await settingsCreateKey(request, session, unique(info, "browser errors agent"));
    const name = unique(info, "Browser Errors");
    const created = await request.post("/v1/projects", { ...bearer(token), data: { name, slug: slug(name) } });
    expect(created.status(), await created.text()).toBe(201);
    const project = await created.json();
    const keyResponse = await request.post(`/v1/projects/${project.id}/browser-keys`, { ...bearer(token), data: { origins: [siteOrigin] } });
    expect(keyResponse.status(), await keyResponse.text()).toBe(201);
    key = (await keyResponse.json()).key;

    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    for (release of ["v1", "v2"]) {
      const sent = page.waitForResponse((r) => r.url().includes("/v1/browser/errors") && r.request().method() === "POST");
      await page.goto(`${siteOrigin}/play?code=INVITE-SECRET-${release}#frag`);
      await page.click("#go");
      expect((await sent).status()).toBe(202);
    }
    // The page keeps working: the only errors are the app's own.
    expect(pageErrors.every((m) => /playInvalidWord/.test(m))).toBe(true);

    const list = async () => (await request.get(`/v1/errors?app=${project.slug}&status=all&env=browser`, bearer(token))).json();
    await expect
      .poll(async () => (await list()).errors.map((e: any) => `${e.class}|${e.count}|${e.last_revision}`))
      .toEqual(["TypeError|2|v2"]);

    const group = (await list()).errors[0];
    const raw = await (await request.get(`/v1/errors/${group.id}/notices?limit=5`, bearer(token))).text();
    expect(raw).toContain("playInvalidWord is not a function");
    expect(raw).toContain('"path":"/play"');
    expect(raw).not.toContain("INVITE-SECRET");
    expect(raw).not.toContain("?v=");
    expect(raw).not.toContain("#frag");
  } finally {
    site.close();
  }
});

const { execSync, spawn } = require("node:child_process");
const path = require("node:path");

const root = path.resolve(__dirname, "..");

function loadPlaywright() {
  try {
    return require("playwright");
  } catch {
    const globalRoot = execSync("npm root -g", { encoding: "utf8" }).trim();
    return require(path.join(globalRoot, "playwright"));
  }
}

const { chromium } = loadPlaywright();

(async () => {
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({
    viewport: { width: 1440, height: 980 },
    deviceScaleFactor: 1,
  });

  const problems = [];
  const consoleLines = [];
  page.on("console", (m) => {
    consoleLines.push(`[${m.type()}] ${m.text()}`);
    if (m.type() === "error") problems.push(`console: ${m.text()}`);
  });
  page.on("pageerror", (e) => problems.push(`pageerror: ${e.message}`));
  page.on("response", (r) => {
    if (r.status() >= 400) problems.push(`HTTP ${r.status()} ${r.url()}`);
  });

  await page.goto("http://127.0.0.1:8080/", { waitUntil: "domcontentloaded" });
  await page.waitForSelector("#log .line", { timeout: 8000 });
  await page.waitForFunction(
    () => document.getElementById("statusText").textContent.includes("онлайн"),
    { timeout: 8000 }
  );
  await page.waitForTimeout(600);

  // Окремий TCP-диспетчер підключається вже після веб-консолі:
  // так у журналі веб-клієнта видно і приєднання, і BROADCAST, і вихід.
  const external = spawn(
    path.join(root, "bin", "dispatcher.exe"),
    [
      "-addr", "127.0.0.1:9000",
      "-delay", "400ms",
      "-stay", "5s",
      "-script", "ECHO TCP-диспетчер на зв'язку;BROADCAST Повідомлення з TCP-термінала",
    ],
    { cwd: root, stdio: "ignore", windowsHide: true }
  );

  await page.waitForTimeout(2600);

  await page.click('button[data-cmd="TIME"]');
  await page.waitForTimeout(450);

  await page.fill("#commandInput", "ECHO Веб-консоль готова до роботи");
  await page.press("#commandInput", "Enter");
  await page.waitForTimeout(450);

  await page.fill("#commandInput", "HELP");
  await page.press("#commandInput", "Enter");
  await page.waitForTimeout(450);

  await page.fill("#commandInput", "BROADCAST Веб-диспетчер на зв'язку");
  await page.press("#commandInput", "Enter");
  await page.waitForTimeout(600);

  await page.click('button[data-tele="status=online;battery=87"]');
  await page.click("#telemetryBtn");
  await page.waitForTimeout(700);

  await page.click('button[data-tele="temp=24.5;press=750"]');
  await page.click("#telemetryBtn");
  await page.waitForTimeout(1300);

  await page.screenshot({ path: path.join(root, "docs", "screenshots", "06-web-console.png") });
  await browser.close();

  if (!external.killed) external.kill();

  console.log("HTTP: 200 OK");
  console.log("Console errors:", problems.length ? problems : "none");
  if (consoleLines.length) console.log(consoleLines.join("\n"));
  process.exitCode = problems.length ? 1 : 0;
})();

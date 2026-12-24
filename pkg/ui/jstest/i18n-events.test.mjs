import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { i18n, inLang } from "./i18n-setup.mjs";
import {
  auditDetail, changeNote, eventMessage, eventReasons, eventSearchText, eventTitle, fold, tables, translateServerText,
} from "../static/js/i18n-events.js";

const { fmtDuration, goDuration } = i18n;
const event = (reason, message, kind = "Deployment", name = "web") => ({ reason, message, involvedObject: { kind, name } });

// Every text below is written the way the Go code writes it.

// ------------------------------------------------------------ events

const events = [
  // [event, Ukrainian title, Ukrainian message, English message]
  [event("Scheduled", "Successfully assigned web-7f9c-x2x to office-pc", "Pod"),
    "Вибрано комп'ютер", "Працюватиме на комп'ютері office-pc", "Will run on office-pc"],
  [event("FailedScheduling", "0/3 nodes are available: 1 node(s) not ready, 2 insufficient memory", "Pod"),
    "Немає відповідного комп'ютера", "Жоден із 3 комп'ютерів не підходить: 1 офлайн, на 2 бракує вільної пам'яті",
    "None of the 3 computers fits: 1 is offline, 2 lack free memory"],
  [event("Started", "Started process (pid 38740)", "Pod"),
    "Запущено", "Процес запущено (ID 38740)", "The process is running (ID 38740)"],
  [event("Killing", "Stopped process", "Pod"), "Зупинено", "Процес зупинено", "The process was stopped"],
  [event("BackOff", "Process exited (Exited, code 1), restarting in 1s", "Pod"),
    "Перезапуск", "Процес завершився з кодом 1, перезапуск через 1 с", "The process exited with code 1, restarting in 1 s"],
  [event("BackOff", "Process exited (Exited, code 0), restarting in 5m0s", "Pod"),
    "Перезапуск", "Процес завершив роботу, перезапуск через 5 хв", "The process finished, restarting in 5 min"],
  [event("BackOff", "Process exited (OOMKilled, code -1), restarting in 1m20s", "Pod"),
    "Перезапуск", "Процес перевищив ліміт пам'яті, перезапуск через 1 хв 20 с", "The process went over its memory limit, restarting in 1 min 20 s"],
  [event("Unhealthy", 'Readiness probe failed: GET http://127.0.0.1:20000/: Get "http://127.0.0.1:20000/": dial tcp 127.0.0.1:20000: connectex: No connection could be made because the target machine actively refused it.', "Pod"),
    "Перевірку не пройдено", "Не готовий приймати відвідувачів: 127.0.0.1:20000 не приймає з'єднань", "Not ready for visitors: 127.0.0.1:20000 does not accept connections"],
  [event("Unhealthy", "Liveness probe failed: GET http://127.0.0.1:20000/healthz returned 503; restarting", "Pod"),
    "Перевірку не пройдено", "Перестав відповідати, тому буде перезапущений: http://127.0.0.1:20000/healthz відповідає кодом 503",
    "Stopped responding and will be restarted: http://127.0.0.1:20000/healthz answered with code 503"],
  [event("Unhealthy", "Readiness probe failed: exec [cmd /c exit 3]: exit status 3: ", "Pod"),
    "Перевірку не пройдено", "Не готовий приймати відвідувачів: команда cmd /c exit 3 завершилася з кодом 3", "Not ready for visitors: the command cmd /c exit 3 ended with code 3"],
  [event("Unhealthy", "Liveness probe failed: exec [node check.js]: context deadline exceeded: still loading; restarting", "Pod"),
    "Перевірку не пройдено", "Перестав відповідати, тому буде перезапущений: команда node check.js не завершилася вчасно: still loading",
    "Stopped responding and will be restarted: the command node check.js did not finish in time: still loading"],
  [event("Unhealthy", "Readiness probe failed: exec [node check.js]: context deadline exceeded: ", "Pod"),
    "Перевірку не пройдено", "Не готовий приймати відвідувачів: команда node check.js не завершилася вчасно", "Not ready for visitors: the command node check.js did not finish in time"],
  [event("OOMKilled", "Out of memory: memory usage 120.5Mi exceeded the limit 100Mi; restarting", "Pod"),
    "Забракло пам'яті", "Використано 120.5Mi пам'яті за ліміту 100Mi, перезапуск", "Used 120.5Mi of memory with a limit of 100Mi, restarting"],
  [event("Evicted", "Evicted from unreachable node laptop", "Pod"),
    "Комп'ютер офлайн", "Екземпляр прибрано, бо комп'ютер laptop офлайн", "Removed because computer laptop is offline"],

  [event("FailedStart", 'exec: "pythn": executable file not found in %PATH%', "Pod"),
    "Не вдалося запустити", "На комп'ютері немає програми pythn", "There is no program called pythn on the computer"],
  [event("FailedStart", 'exec: "C:\\\\apps\\\\web.exe": file does not exist', "Pod"),
    "Не вдалося запустити", "Немає файлу C:\\apps\\web.exe", "There is no file C:\\apps\\web.exe"],
  [event("FailedStart", "fork/exec C:\\apps\\web.exe: The system cannot find the file specified.", "Pod"),
    "Не вдалося запустити", "Немає файлу C:\\apps\\web.exe", "There is no file C:\\apps\\web.exe"],
  [event("FailedStart", "fork/exec C:\\apps\\web.exe: Access is denied.", "Pod"),
    "Не вдалося запустити", "Немає дозволу запустити C:\\apps\\web.exe", "No permission to run C:\\apps\\web.exe"],
  [event("FailedStart", "fork/exec /srv/web: exec format error", "Pod"),
    "Не вдалося запустити", "/srv/web — не програма для цієї системи", "/srv/web is not a program for this system"],
  [event("FailedStart", "chdir C:\\nowhere: The system cannot find the file specified.", "Pod"),
    "Не вдалося запустити", "Не вдалося відкрити робочу теку C:\\nowhere", "The working folder C:\\nowhere cannot be opened"],
  [event("FailedStart", "host port 8080 is already in use", "Pod"),
    "Не вдалося запустити", "Порт 8080 на комп'ютері вже зайнятий", "Port 8080 on the computer is already taken"],
  [event("FailedStart", "no free ports in range 20000-29999", "Pod"),
    "Не вдалося запустити", "Немає вільного порту між 20000 і 29999", "No free port between 20000 and 29999"],
  [event("FailedStart", 'secret "bot": Secret "bot" not found', "Pod"),
    "Не вдалося запустити", "Немає секрету bot", "There is no secret bot"],
  [event("FailedStart", 'key "TOKEN" not found in secret "bot"', "Pod"),
    "Не вдалося запустити", "У секреті bot немає ключа TOKEN", "Secret bot has no key TOKEN"],
  [event("FailedStart", 'key "MODE" not found in configmap "settings"', "Pod"),
    "Не вдалося запустити", "У конфігу settings немає ключа MODE", "Config settings has no key MODE"],
  [event("FailedStart", 'volume "data": host path: CreateFile C:\\nowhere: The system cannot find the file specified.', "Pod"),
    "Не вдалося запустити", "Немає теки C:\\nowhere (том data)", "There is no folder C:\\nowhere (volume data)"],
  [event("FailedStart", "git is not installed on computer office-pc", "Pod"),
    "Не вдалося запустити", "На комп'ютері office-pc не встановлено git", "git is not installed on computer office-pc"],
  [event("FailedStart", "git clone failed: exit status 128", "Pod"),
    "Не вдалося запустити", "Не вдалося отримати код із Git, подробиці в логах", "Could not get the code from Git, see the logs"],
  [event("FailedStart", "build command failed: cmd /C failed: exit status 1", "Pod"),
    "Не вдалося запустити", "Команда збирання завершилася з кодом 1, подробиці в логах", "The build command ended with code 1, see the logs"],

  [event("Scaled", "Scaled to 5 replicas"), "Змінено кількість", "Кількість екземплярів змінено на 5", "Number of instances set to 5"],
  [event("DeploymentRollback", "Rolled back to revision 2"), "Відкат", "Повернення до версії v2", "Back to version v2"],
  [event("RolloutRestart", "Rolling restart requested"), "Запит на перезапуск", "Усі екземпляри буде перезапущено", "All instances will be restarted"],
  [event("DemoCreated", "Demo app deployed, reachable on port 8080"), "Демозастосунок створено", "Доступний на порту 8080", "Available on port 8080"],
  [event("NewReplicaSet", "Created replica set web-7f9c (revision 3)"), "Нова версія", "Створено версію v3 (web-7f9c)", "Created version v3 (web-7f9c)"],
  [event("ScalingReplicaSet", "Scaled up replica set web-7f9c from 1 to 3"), "Зміна кількості", "Екземпляри версії web-7f9c: 1 → 3", "Instances of version web-7f9c: 1 → 3"],
  [event("RolloutComplete", "Revision 3 is available (3/3 ready)"),
    "Розгортання завершено", "Версія v3 працює, готово 3 з 3 екземплярів", "Version v3 is running, 3 of 3 instances ready"],
  [event("RolloutComplete", "Revision 3 is available (1/1 ready)"),
    "Розгортання завершено", "Версія v3 працює, готово 1 з 1 екземпляра", "Version v3 is running, 1 of 1 instance ready"],
  [event("NewCommit", "Deploying commit 9d5bbce"), "Новий коміт", "Розгортання коміту 9d5bbce", "Deploying commit 9d5bbce"],
  [event("GitError", "git ls-remote failed: fatal: unable to access 'https://github.com/x/y/': Could not resolve host: github.com"),
    "Помилка Git", "Немає зв'язку з Git-сервером. Перевірте адресу й інтернет.", "No contact with the Git server. Check the address and the internet connection."],
  [event("ScaledUp", "Autoscaler changed instances from 1 to 3 (CPU 85%, memory 40%)"),
    "Додано екземпляри", "Автомасштабування: 1 → 3 екземпляри (процесор 85%, пам'ять 40%)", "Autoscaling: 1 → 3 instances (CPU 85%, memory 40%)"],
  [event("ScaledDown", "Autoscaler changed instances from 5 to 1 ()"),
    "Прибрано екземпляри", "Автомасштабування: 5 → 1 екземпляр", "Autoscaling: 5 → 1 instance"],

  [event("SuccessfulCreate", "Created pod web-7f9c-x2x", "ReplicaSet"), "Новий екземпляр", "Створено web-7f9c-x2x", "Created web-7f9c-x2x"],
  [event("SuccessfulCreate", "Created pod monitor-abc on office-pc", "DaemonSet"),
    "Новий екземпляр", "Створено monitor-abc на комп'ютері office-pc", "Created monitor-abc on office-pc"],
  [event("SuccessfulCreate", "Started job backup-28571040", "CronJob"), "Запуск за розкладом", "Запущено backup-28571040", "Started backup-28571040"],
  [event("SuccessfulDelete", "Deleted pod web-7f9c-x2x", "ReplicaSet"), "Екземпляр видалено", "Видалено web-7f9c-x2x", "Removed web-7f9c-x2x"],
  [event("RemovedFinishedPod", "Removed Failed pod web-7f9c-x2x", "ReplicaSet"),
    "Прибрано", "Прибрано web-7f9c-x2x: він завершився збоєм", "Removed web-7f9c-x2x, which had failed"],
  [event("Updating", "Replacing monitor-abc on office-pc with the new version", "DaemonSet"),
    "Оновлення", "Заміна monitor-abc на комп'ютері office-pc новою версією", "Replacing monitor-abc on office-pc with the new version"],
  [event("JobAlreadyActive", "Skipped the run at 15:04 because the previous job is still running", "CronJob"),
    "Запуск пропущено", "О 15:04 ще тривав попередній запуск", "The previous run was still going at 15:04"],
  [event("ManualRun", "Started job backup-manual-1766579000 manually", "CronJob"),
    "Запущено вручну", "Запущено backup-manual-1766579000", "Started backup-manual-1766579000"],
  [event("Completed", "Job completed successfully", "Job"), "Готово", "Завдання успішно виконано", "The job finished successfully"],
  [event("BackoffLimitExceeded", "Job failed: too many failed attempts", "Job"), "Збій завдання", "Забагато невдалих спроб", "Too many failed attempts"],
  [event("DeadlineExceeded", "Job was running longer than its deadline", "Job"),
    "Час вичерпано", "Завдання виконувалося довше, ніж дозволено", "The job took longer than allowed"],

  [event("NodeReady", "Node office-pc is ready", "Node"), "Комп'ютер онлайн", "Комп'ютер office-pc на зв'язку", "Computer office-pc is connected"],
  [event("NodeNotReady", "Node laptop stopped posting heartbeats 1m16s ago", "Node"),
    "Комп'ютер офлайн", "Комп'ютер laptop не виходить на зв'язок уже 1 хв 16 с", "No contact with computer laptop for 1 min 16 s"],
  [event("PortUnavailable", "Cannot listen on 0.0.0.0:8080: listen tcp 0.0.0.0:8080: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.", "Service"),
    "Порт недоступний", "Не вдалося відкрити порт 8080: його вже зайняла інша програма", "Could not open port 8080: another program already uses it"],
  [event("PortUnavailable", "Cannot listen on :80: listen tcp :80: bind: permission denied", "Service"),
    "Порт недоступний", "Не вдалося відкрити порт 80: система цього не дозволяє", "Could not open port 80: the system does not allow it"],
];

test("events are shown in the chosen language", () => {
  for (const [e, title, uk, en] of events) {
    inLang("uk", () => {
      assert.equal(eventTitle(e), title);
      assert.equal(eventMessage(e), uk);
    });
    inLang("en", () => assert.equal(eventMessage(e), en));
  }
});

test("English event titles are plain words too", () => {
  inLang("en", () => {
    assert.equal(eventTitle(event("RolloutComplete", "")), "Rollout complete");
    assert.equal(eventTitle(event("SuccessfulCreate", "", "ReplicaSet")), "New instance");
    assert.equal(eventTitle(event("SuccessfulCreate", "", "CronJob")), "Run started");
    for (const reason of eventReasons) assert.doesNotMatch(eventTitle(event(reason.split(".").pop(), "")), /[a-z][A-Z]/, reason);
  });
});

test("unknown events are shown as the server wrote them", () => {
  for (const code of ["uk", "en"]) {
    inLang(code, () => {
      const e = event("SomethingNew", "The flux capacitor is charged (1.21 GW)");
      assert.equal(eventTitle(e), "SomethingNew");
      assert.equal(eventMessage(e), e.message);
      assert.equal(eventMessage(event("Started", "Started two processes")), "Started two processes"); // known reason, new message
      assert.equal(eventTitle(event("constructor", "")), "constructor");
      assert.equal(eventMessage(event("Started", undefined)), undefined);
    });
  }
});

test("the search finds an event by what is shown and by what the server wrote", () => {
  inLang("uk", () => {
    const text = eventSearchText(event("OOMKilled", "Out of memory: memory usage 120Mi exceeded the limit 100Mi; restarting", "Pod", "web-x2x"));
    for (const query of ["забракло пам'яті", "Забракло пам’яті", "OOMKilled", "exceeded the limit", "ЕКЗЕМПЛЯР", "web-x2x"]) {
      assert.ok(text.includes(fold(query)), query);
    }
    assert.ok(!text.includes(fold("диск")));
  });
});

// ------------------------------------------------------------ statuses and errors

const texts = [
  // [what the server says, Ukrainian, English]
  // instances
  ["process exited with code 0", "Процес успішно завершився", "The process finished successfully"],
  ["process exited with code 3", "Процес завершився з кодом 3", "The process exited with code 3"],
  ['exec: "pyton": executable file not found in %PATH%; next attempt in 30s', "На комп'ютері немає програми pyton, наступна спроба через 30 с", "There is no program called pyton on the computer, next attempt in 30 s"],
  ["host port 80 is already in use; next attempt in 1m0s", "Порт 80 на комп'ютері вже зайнятий, наступна спроба через 1 хв", "Port 80 on the computer is already taken, next attempt in 1 min"],
  ['exec: "pyton": executable file not found in %PATH%', "На комп'ютері немає програми pyton", "There is no program called pyton on the computer"],
  ["the log file cannot be written: open C:\\logs\\a.log: Access is denied.; next attempt in 2s", "Не вдалося записати файл логу: open C:\\logs\\a.log: Access is denied., наступна спроба через 2 с", "The log file cannot be written: open C:\\logs\\a.log: Access is denied., next attempt in 2 s"],
  ["back-off 40s restarting process (Exited, exit code 1)", "Процес завершився з кодом 1, пауза перед перезапуском — 40 с", "The process exited with code 1, waiting 40 s before the restart"],
  ["fetching source code from Git", "Завантаження коду з Git", "Downloading the code from Git"],
  ["building: npm ci && npm run build", "Збирання: npm ci && npm run build", "Building: npm ci && npm run build"],
  ["0/0 nodes are available: no nodes registered", "Жодного комп'ютера не підключено", "No computers are connected"],
  ["0/1 nodes are available: 1 node(s) unschedulable", "Комп'ютер призупинено", "The computer is paused"],
  ["0/1 nodes are available: 1 node(s) didn't match node selector", "На комп'ютері немає потрібних міток", "The computer does not have the required labels"],
  ["0/21 nodes are available: 20 insufficient cpu, 1 node(s) didn't have free ports",
    "Жоден із 21 комп'ютера не підходить: на 20 бракує ресурсів процесора, на 1 зайнятий потрібний порт",
    "None of the 21 computers fits: 20 lack free CPU, the port is taken on 1"],
  // computers, schedules, autoscaling
  ["agent stopped posting heartbeats", "Комп'ютер не виходить на зв'язок", "The computer does not respond"],
  ['app "web" not found', "Застосунку web немає", "There is no app web"],
  ["waiting for usage data from running instances", "Очікування даних про навантаження екземплярів", "Waiting for the instances to report their load"],
  ["invalid schedule: expected exactly 5 fields, found 3: [* * *]",
    "Неправильний розклад: потрібно 5 частин через пробіл, а не 3", "The schedule is not valid: it needs 5 parts separated by spaces, not 3"],
  ["invalid schedule: end of range (99) above maximum (59): 99", "Неправильний розклад: 99 — забагато, найбільше значення 59", "The schedule is not valid: 99 is too large, the most is 59"],
  ['invalid schedule: failed to parse int from x: strconv.Atoi: parsing "x": invalid syntax', "Неправильний розклад: «x» — не число", 'The schedule is not valid: "x" is not a number'],
  ["invalid schedule: there is no such date", "Неправильний розклад: такої дати не буває", "The schedule is not valid: there is no such date"],
  ["invalid schedule: unrecognized descriptor: @sometimes", "Неправильний розклад: скорочення @sometimes не існує", "The schedule is not valid: there is no shortcut @sometimes"],
  // notifications
  ['telegram answered 401: {"ok":false,"error_code":401,"description":"Unauthorized"}', "Telegram не приймає токен бота. Перевірте його.", "Telegram does not accept the bot token. Check it."],
  ['telegram answered 400: {"ok":false,"error_code":400,"description":"Bad Request: chat not found"}',
    "Telegram не знаходить цей чат. Перевірте ID чату й спершу напишіть щось боту.", "Telegram cannot find this chat. Check the chat ID and write something to the bot first."],
  ["discord answered 404: ", "Discord більше не приймає цей вебхук. Створіть новий.", "Discord no longer accepts this webhook. Create a new one."],
  ["slack answered 500: server_error", "Slack відповів кодом 500: server_error", "Slack answered with code 500: server_error"],
  ['send failed: Post "https://discord.com/api/webhooks/1/x": dial tcp: lookup discord.com: no such host',
    "Не вдалося надіслати: discord.com не знайдено, перевірте адресу й інтернет", "Could not send: discord.com was not found, check the address and the internet connection"],
  ['send failed: unsupported protocol scheme "ftp"',
    "Не вдалося надіслати: неправильна адреса, вона має починатися з http:// або https://",
    "Could not send: the address is not valid, it must start with http:// or https://"],
  ['send failed: invalid port ":x" after host',
    "Не вдалося надіслати: неправильна адреса, вона має починатися з http:// або https://",
    "Could not send: the address is not valid, it must start with http:// or https://"],
  ['send failed: Post "https://api.telegram.org/bot***/sendMessage": context deadline exceeded (Client.Timeout exceeded while awaiting headers)',
    "Не вдалося надіслати: немає відповіді вчасно", "Could not send: no answer in time"],
  ["cannot decrypt value (was the secret key replaced?)",
    "Не вдалося прочитати збережений секрет: ключ шифрування замінено. Введіть його ще раз.", "A saved secret cannot be read: the encryption key was replaced. Enter it again."],
  // access
  ["anna may not delete deployments in project shop", "Ваша роль цього не дозволяє.", "Your role does not allow this."],
  ["forbidden: you may not create secrets in the whole cluster", "Ваша роль цього не дозволяє.", "Your role does not allow this."],
  ["password must be at least 8 characters", "Пароль має містити щонайменше 8 символів.", "The password must be at least 8 characters long."],
  ["you cannot delete your own account", "Не можна видалити власний акаунт.", "You cannot delete your own account."],
  ['unknown role "boss"', "Ролі boss не існує.", "There is no role boss."],
  ["this is the last cluster admin; give someone else the cluster-admin role first",
    "Це останній адмін кластера. Спершу надайте цю роль комусь іншому.", "This is the last cluster admin. Give someone else the cluster admin role first."],
  ['the role "admin" allows more than you may do yourself, so you cannot give it to others',
    "Роль «Адмін» дає більше прав, ніж маєте ви, тож надати її іншим ви не можете.", "The role Admin gives more rights than you have, so you cannot give it to others."],
  ["forbidden: this would give more rights than you have yourself", "Не можна надати більше прав, ніж маєте ви самі.", "You cannot give more rights than you have yourself."],
  ["user:olena may do more than you, so you cannot get access to it",
    "Акаунт olena має більше прав, ніж ви, тож отримати доступ до нього ви не можете.", "The account olena has more rights than you, so you cannot get access to it."],
  ["serviceaccount:ci may do more than you, so you cannot get access to it",
    "Акаунт ci має більше прав, ніж ви, тож отримати доступ до нього ви не можете.", "The account ci has more rights than you, so you cannot get access to it."],
  ["the agent on computer office-pc has an old cluster token; restart it with the current one",
    "Комп'ютер office-pc досі має старий токен кластера. Перезапустіть там flotilla з новим токеном (Налаштування → Комп'ютери).",
    "The computer office-pc still has the old cluster token. Restart flotilla there with the new one (Settings → Computers)."],
  // objects
  ['Secret "keys" already exists', "Секрет keys уже існує.", "Secret keys already exists."],
  ['Deployment "web" not found', "Застосунок web не знайдено.", "App web was not found."],
  ['Deployment "web": conflict: object was modified, please retry', "Хтось щойно це змінив. Спробуйте ще раз.", "Someone changed this a moment ago. Try again."],
  ['Deployment "web": UID mismatch: conflict: object was modified, please retry', "Цей об'єкт уже замінено новим. Оновіть сторінку.", "This was replaced by a new object. Reload the page."],
  ['document 1 (Deployment): json: cannot unmarshal into resource list: invalid cpu quantity "abc"',
    "«abc» — неправильна кількість процесора. Приклади: 500m, 0.5, 2.", '"abc" is not an amount of CPU. Examples: 500m, 0.5, 2.'],
  ['document 2 (Service): json: unknown field "prots"', "Частина 2 (Service): поля «prots» не існує", 'Part 2 (Service): there is no field "prots"'],
  ["document 1: error converting YAML to JSON: yaml: line 4: mapping values are not allowed in this context",
    "Частина 1: помилка в рядку 4: mapping values are not allowed in this context", "Part 1: mistake in line 4: mapping values are not allowed in this context"],
  ['document 3: unknown kind "Deploymnt"', "flotilla не знає виду об'єктів «Deploymnt» (kind).", 'flotilla does not know the kind "Deploymnt".'],
  // the rest of the API
  ["pod web-x2x is not scheduled yet", "Екземпляр ще очікує на комп'ютер, тому логів поки немає.", "This instance is still waiting for a computer, so there are no logs yet."],
  ['Get "https://192.168.0.5:7071/logs/web-x2x": dial tcp 192.168.0.5:7071: i/o timeout', "Немає зв'язку з комп'ютером, на якому працює екземпляр.", "No contact with the computer this instance runs on."],
  ["no free port between 8080 and 8099", "Немає вільного порту між 8080 і 8099.", "No free port between 8080 and 8099."],
  // Git
  ["branch \"dev\" not found in https://github.com/x/y", "У репозиторії немає гілки dev.", "The repository has no branch dev."],
  ["git ls-remote failed: remote: Repository not found.\nfatal: repository 'https://github.com/x/y/' not found",
    "Репозиторій не знайдено або він приватний. Перевірте адресу.", "The repository was not found or is private. Check the address."],
  ["git ls-remote failed: fatal: could not read Username for 'https://github.com': terminal prompts disabled",
    "Репозиторій не знайдено або він приватний. Перевірте адресу.", "The repository was not found or is private. Check the address."],
  ['cannot run git (is it installed?): exec: "git": executable file not found in %PATH%', "На комп'ютері з flotilla не встановлено Git.", "Git is not installed on the computer running flotilla."],
];

test("statuses and errors are shown in the chosen language", () => {
  for (const [text, uk, en] of texts) {
    inLang("uk", () => assert.equal(translateServerText(text), uk));
    inLang("en", () => assert.equal(translateServerText(text), en));
  }
});

test("unknown and empty texts stay as they are", () => {
  for (const code of ["uk", "en"]) {
    inLang(code, () => {
      for (const text of ["the disk is full", "0/2 nodes are available: 2 node(s) on fire", "", null, undefined]) {
        assert.equal(translateServerText(text), text);
      }
    });
  }
});

test("a rejected form says what to fix", () => {
  const cases = [
    ["metadata.name: required; spec.template.spec.command: required", "Введіть назву; Введіть команду для запуску", "Enter a name; Enter the command to run"],
    ["spec.schedule: expected exactly 5 fields, found 1: [daily]", "Розклад: потрібно 5 частин через пробіл, а не 1", "Schedule: it needs 5 parts separated by spaces, not 1"],
    ["spec.ports[0].port: must be between 1 and 65535", "Порт: має бути від 1 до 65535", "Port: must be between 1 and 65535"],
    ["spec.maxReplicas: must be >= minReplicas", "Максимум екземплярів: не може бути меншим за мінімум", "Maximum instances: must be >= minReplicas"],
    ["spec.type: must be telegram, discord, slack or webhook", "spec.type: має бути telegram, discord, slack або webhook", "spec.type: must be telegram, discord, slack or webhook"],
    ['data: invalid key "a/b"', "«a/b» не може бути ключем: скісні риски не дозволені", '"a/b" cannot be a key: slashes are not allowed'],
    ["spec.warp: the engine is cold", "spec.warp: the engine is cold", "spec.warp: the engine is cold"],
    ["something else entirely", "something else entirely", "something else entirely"],
  ];
  for (const [list, uk, en] of cases) {
    inLang("uk", () => assert.equal(translateServerText(`invalid object: ${list}`), uk));
    inLang("en", () => assert.equal(translateServerText(`invalid object: ${list}`), en));
  }
});

// ------------------------------------------------------------ the Go code

const goFiles = (...dirs) => dirs.flatMap((dir) => {
  const base = new URL(`../../${dir}/`, import.meta.url);
  return readdirSync(base).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go")).map((f) => readFileSync(new URL(f, base), "utf8"));
}).join("\n");

test("every event of the Go code has a title", () => {
  const source = goFiles("agent", "apiserver", "controller", "proxy", "scheduler");
  const reasons = [...source.matchAll(/api\.Event(?:Normal|Warning), "(\w+)"/g), ...source.matchAll(/reason :?= "(Scaled\w+)"/g), ...source.matchAll(/finish\(api\.\w+, "(\w+)"/g)].map((m) => m[1]);
  assert.ok(new Set(reasons).size > 25, "the pattern no longer finds the events");
  for (const reason of reasons) assert.ok(eventReasons.includes(reason), `${reason} has no title in i18n-events.js`);
});

test("every validation message has a Ukrainian text", () => {
  const formats = [...goFiles("api").matchAll(/\baddf\("((?:[^"\\]|\\.)*)"/g)].map((m) => m[1]).filter((f) => !f.endsWith("%v"));
  assert.ok(formats.length > 60, "the pattern no longer finds the messages");
  inLang("uk", () => {
    for (const format of formats) {
      const text = format.replace(/^%s/, "spec.template.spec").replace(/%d/g, "2").replace(/%q/g, '"x"').replace(/%s/g, "x");
      if (/^status\./.test(text)) continue; // only the agents set the status
      const shown = translateServerText(`invalid object: ${text}`);
      assert.match(shown, /\p{Script=Cyrillic}/u, `${text} is shown as "${shown}"`);
    }
  });
});

// ------------------------------------------------------------ rules

test("both languages of a rule use the groups of its pattern", () => {
  const names = (text) => [...new Set([...text.matchAll(/\{(\w+)(?:\|[^{}]*)?\}/g)].map((m) => m[1]))].sort();
  for (const [table, rules] of Object.entries(tables)) {
    for (const [pattern, en, uk] of rules) {
      const groups = [...pattern.source.matchAll(/\(\?<(\w+)>/g)].map((m) => m[1]);
      for (const text of [en, uk]) {
        if (typeof text !== "string") continue;
        for (const name of names(text)) assert.ok(groups.includes(name), `${table}: {${name}} in "${text}" is not in ${pattern}`);
      }
      if (typeof en === "string" && typeof uk === "string") assert.deepEqual(names(uk), names(en), `${table}: ${pattern}`);
    }
  }
});

test("a single error never looks like a list of problems", () => {
  // lists of problems are split at "; ", see errorBox() in views/common.js
  for (const [table, rules] of Object.entries(tables)) {
    for (const [, ...both] of rules) {
      for (const text of both) if (typeof text === "string") assert.ok(!text.includes("; "), `${table}: ${text}`);
    }
  }
});

// ------------------------------------------------------------ audit log and versions

test("details of the audit log", () => {
  const cases = [
    ["replicas: 2 → 3", "екземпляри: 2 → 3", "instances: 2 → 3"],
    ["to version 4", "до версії v4", "to version v4"],
    ["role: cluster-admin", "роль: Адмін кластера", "role: Cluster admin"],
    ["turned off", "вимкнено", "turned off"],
    ["new password", "новий пароль", "new password"],
    ["no account with this name", "немає акаунта з таким ім'ям", "no account with this name"],
    ["started backup-manual-1766579000", "запущено backup-manual-1766579000", "started backup-manual-1766579000"],
    ["deployment/web created, service/web unchanged", "deployment/web створено, service/web без змін", "deployment/web created, service/web unchanged"],
    ["something new", "something new", "something new"],
    ["", "", ""],
  ];
  for (const [text, uk, en] of cases) {
    inLang("uk", () => assert.equal(auditDetail(text), uk));
    inLang("en", () => assert.equal(auditDetail(text), en));
  }
  assert.equal(auditDetail(undefined), "");
});

test("changed fields in the audit log are named as in the forms", () => {
  // written by a real server while the objects were edited, see describeChange() in auditing.go
  const cases = [
    ["unschedulable: — → true", "призупинено", "paused"],
    ["unschedulable: true → —", "відновлено", "resumed"],
    ["suspend: — → true", "призупинено", "paused"],
    ["jobTemplate.spec.template.spec.command[2]: echo a → echo b, suspend: true → —", "команда: echo a → echo b, відновлено", "command: echo a → echo b, resumed"],
    ["env MODE: — → dev, env VERSION: — → v1, beta, workingDir: — → C:\\sites\\web",
      "змінна MODE: — → dev, змінна VERSION: — → v1, beta, робоча тека: — → C:\\sites\\web",
      "variable MODE: — → dev, variable VERSION: — → v1, beta, working folder: — → C:\\sites\\web"],
    ["env MODE: dev → —, env MODE.valueFrom.secretKeyRef.key: — → TOKEN, env MODE.valueFrom.secretKeyRef.name: — → bot-token",
      "змінна MODE: dev → —, ключ змінної MODE: — → TOKEN, змінна MODE із секрету: — → bot-token",
      "variable MODE: dev → —, key of variable MODE: — → TOKEN, variable MODE from secret: — → bot-token"],
    ["volumes conf.configMap: — → settings, volumes data.hostPath: — → C:\\data", "тека conf з конфігу: — → settings, тека data: — → C:\\data", "folder conf from config: — → settings, folder data: — → C:\\data"],
    ["resources.limits.memory: — → 512Mi, resources.requests.cpu: — → 250m", "ліміт пам'яті: — → 512Mi, резерв процесора: — → 250m", "memory limit: — → 512Mi, reserved CPU: — → 250m"],
    ["livenessProbe.failureThreshold: — → 3, livenessProbe.httpGet.path: — → /, livenessProbe.httpGet.port: — → http, livenessProbe.initialDelaySeconds: — → 10, +5 more",
      "невдалих перевірок поспіль: — → 3, сторінка для перевірки: — → /, порт для перевірки: — → http, перша перевірка через: — → 10 с, ще 5 змін",
      "failed checks in a row: — → 3, page to check: — → /, port to check: — → http, first check after: — → 10 s, 5 more changes"],
    ["strategy.rollingUpdate.maxSurge: 25% → —, strategy.rollingUpdate.maxUnavailable: 25% → —, strategy.type: RollingUpdate → Recreate",
      "як оновлювати: По одному, без простою → Зупинити всі, потім запустити нові", "how to update: One by one, without downtime → Stop all, then start new"],
    ["source.git.pollIntervalSeconds: — → 60", "автоматичне розгортання ввімкнено", "automatic deployment turned on"],
    ["source.git.pollIntervalSeconds: 60 → 300", "перевіряти нові коміти раз на: 1 хв → 5 хв", "check for new commits every: 1 min → 5 min"],
    ["concurrencyPolicy: Allow → Replace, schedule: 0 3 * * * → 0 4 * * 1,2",
      "якщо попередній запуск ще триває: Запускати паралельно → Зупинити старий запуск, розклад: 0 3 * * * → 0 4 * * 1,2",
      "if the previous run is still going: Run in parallel → Stop the old run, schedule: 0 3 * * * → 0 4 * * 1,2"],
    ["maxReplicas: 3 → 6, minReplicas: 1 → 2, targetCPUPercent: 70 → 50", "максимум екземплярів: 3 → 6, мінімум екземплярів: 1 → 2, бажане навантаження процесора, %: 70 → 50", "maximum instances: 3 → 6, minimum instances: 1 → 2, target CPU, %: 70 → 50"],
    ["ports[0].port: 34160 → 34161, ports[0].targetPort: — → http, selector.app: web → shop", "порт: 34160 → 34161, порт екземпляра: — → http, мітка екземплярів app: web → shop", "port: 34160 → 34161, instance port: — → http, instance label app: web → shop"],
    ["rules[0].host: — → blog.local, rules[0].paths[0].stripPrefix: — → true", "домен: — → blog.local, прибрати шлях: — → так", "host name: — → blog.local, strip path: — → yes"],
    ["disabled changed, url changed", "увімкнено або вимкнено, адреса: змінено", "turned on or off, address changed"],
    // a variable that looks like a password hides its value, the others do not
    ["env DB_PASSWORD changed, replicas: 2 → 3", "змінна DB_PASSWORD: змінено, екземпляри: 2 → 3", "variable DB_PASSWORD changed, instances: 2 → 3"],
    ["subjects ivan.kind: User → —", "прибрано ivan", "removed ivan"],
    ["role: view → edit", "роль: Глядач → Редактор", "role: Viewer → Editor"],
    ["labels.flotilla.io/project: — → home", "проєкт: — → home", "project: — → home"],
    // a field that only YAML has keeps its name
    ["revisionHistoryLimit: 10 → 5", "revisionHistoryLimit: 10 → 5", "revisionHistoryLimit: 10 → 5"],
  ];
  for (const [text, uk, en] of cases) {
    inLang("uk", () => assert.equal(auditDetail(text), uk));
    inLang("en", () => assert.equal(auditDetail(text), en));
  }
});

test("the keys of configs and secrets are people's own words", () => {
  const config = "description: one → one, two: three → four, replicas: 2 → 3, url: http://a → http://b";
  inLang("uk", () => {
    assert.equal(auditDetail(config, "configmaps"), config);
    assert.equal(auditDetail("suspend: true → no, +1 more", "configmaps"), "suspend: true → no, ще 1 зміна");
    assert.equal(auditDetail("TOKEN changed, url changed", "secrets"), "TOKEN: змінено, url: змінено");
  });
  inLang("en", () => assert.equal(auditDetail("TOKEN changed, url changed", "secrets"), "TOKEN changed, url changed"));
});

test("notes of versions: flotilla's own are translated, people's are not", () => {
  inLang("uk", () => {
    assert.equal(changeNote("demo app"), "демозастосунок");
    assert.equal(changeNote("commit 9d5bbce (automatic)"), "коміт 9d5bbce (автоматично)");
    assert.equal(changeNote("created in the dashboard"), "створено в панелі");
    assert.equal(changeNote("created from a template"), "створено із шаблону");
    assert.equal(changeNote("fix the demo app"), "fix the demo app");
  });
  inLang("en", () => {
    assert.equal(changeNote("створено в панелі"), "created in the dashboard");
    assert.equal(changeNote("commit 9d5bbce (manual)"), "commit 9d5bbce (manual)");
    assert.equal(changeNote("виправлено помилку"), "виправлено помилку");
  });
});

// ------------------------------------------------------------ durations

test("durations show the two largest units", () => {
  const cases = [
    [0, "0 с", "0 s"], [0.4, "0 с", "0 s"], [5, "5 с", "5 s"], [60, "1 хв", "1 min"], [192, "3 хв 12 с", "3 min 12 s"],
    [3600, "1 год", "1 h"], [3725, "1 год 2 хв", "1 h 2 min"], [86400, "1 день", "1 day"], [2 * 86400 + 3 * 3600, "2 дні 3 год", "2 days 3 h"],
    [5 * 86400 + 60, "5 днів", "5 days"], [-3, "0 с", "0 s"],
  ];
  for (const [seconds, uk, en] of cases) {
    inLang("uk", () => assert.equal(fmtDuration(seconds), uk));
    inLang("en", () => assert.equal(fmtDuration(seconds), en));
  }
});

test("Go durations are translated, other texts are not", () => {
  inLang("uk", () => {
    assert.equal(goDuration("1m30s"), "1 хв 30 с");
    assert.equal(goDuration("2h0m0s"), "2 год");
    assert.equal(goDuration("1.5h"), "1 год 30 хв");
    assert.equal(goDuration("500ms"), "1 с");
    assert.equal(goDuration("soon"), "soon");
    assert.equal(goDuration("5 minutes"), "5 minutes");
  });
});

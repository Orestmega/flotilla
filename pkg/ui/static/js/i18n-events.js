// What the server says, in the reader's language. The Go code writes events,
// statuses, errors and audit details in English (the CLI prints them as they
// are); the dashboard recognises them by pattern and shows a plain sentence
// instead. A text without a pattern is shown exactly as the server wrote it.
//
//   eventTitle(e), eventMessage(e)    an event: "BackOff" → "Перезапуск"
//   translateServerText(text)         a status message or an API error
//   auditDetail(text, resource)       what an action of a person changed
//   changeNote(text)                  the note of an app's version
import { dict, fill, fmtDuration, goDuration, lang, t } from "./i18n.js";

const local = (en, uk) => (lang() === "uk" ? uk : en);

/**
 * translate(rules, text) uses the first rule whose pattern matches, or
 * returns undefined. A rule is [pattern, English, Ukrainian]:
 *
 *   {name} in a translation is the named group of the pattern, with plural
 *   forms as in t(); some groups are translated themselves, see `inner`.
 *   null keeps the server's own (English) text.
 *   [pattern, "some.key"] uses a text of the dictionaries.
 *   A function builds what a template cannot; undefined = no match after all.
 */
function translate(rules, text) {
  for (const [pattern, ...texts] of rules) {
    const found = pattern.exec(text);
    if (!found) continue;
    const vars = { ...found.groups };
    for (const name of Object.keys(vars)) vars[name] = inner[name]?.(vars[name], vars) ?? vars[name] ?? "";
    const to = texts.length > 1 ? local(...texts) : texts[0];
    if (to === null) return text;
    const out = typeof to === "function" ? to(vars) : texts.length > 1 ? fill(to, vars) : t(to, vars);
    if (out !== undefined) return out;
  }
  return undefined;
}

// Groups that are translated before they are put into a sentence.
const inner = {
  d: goDuration, // 1m30s
  why: (text) => translate(reasons, text) ?? text, // the reason inside a longer message
  start: (text) => translate(startProblems, text) ?? text, // why a process could not start
  kind: (kind) => t(`kind.${kind}`, {}, kind), // Deployment
  role: (role) => t(`role.${role}`, {}, role), // cluster-admin
  type: (type) => t(`notify.type.${type}`, {}, type), // telegram
  cmd: (cmd) => cmd.replaceAll("\\\\", "\\"), // Go quotes C:\\app.exe
  end: (end, { code }) => {
    if (end === "Exited" && code === "0") return local("The process finished", "Процес завершив роботу");
    const texts = {
      OOMKilled: ["The process went over its memory limit", "Процес перевищив ліміт пам'яті"],
      LivenessProbeFailed: ["The process stopped responding", "Процес перестав відповідати"],
      StartError: ["The process could not start", "Не вдалося запустити процес"],
    }[end] || ["The process exited with code {code}", "Процес завершився з кодом {code}"];
    return fill(local(...texts), { code });
  },
};

// ------------------------------------------------------------ events

// Why a process could not start: in an event and in the status of the instance.
const startProblems = [
  [/^exec: "(?<cmd>[^"]*)": executable file not found/, "There is no program called {cmd} on the computer", "На комп'ютері немає програми {cmd}"],
  [/^exec: "(?<cmd>[^"]*)": (?:.*: )?(?:file does not exist|no such file)/, "There is no file {cmd}", "Немає файлу {cmd}"],
  [/^chdir (?<path>.+?): /, "The working folder {path} cannot be opened", "Не вдалося відкрити робочу теку {path}"],
  [/^fork\/exec .+: The directory name is invalid/, "The working folder does not exist", "Робочої теки не існує"],
  [/^fork\/exec (?<path>.+?): (?:The system cannot find|no such file)/, "There is no file {path}", "Немає файлу {path}"],
  [/^fork\/exec (?<path>.+?): (?:Access is denied|permission denied)/, "No permission to run {path}", "Немає дозволу запустити {path}"],
  [/^fork\/exec (?<path>.+?): (?:%1 is not a valid|This version of %1|exec format error)/, "{path} is not a program for this system", "{path} — не програма для цієї системи"],
  [/^host port (?<port>\d+) is already in use$/, "Port {port} on the computer is already taken", "Порт {port} на комп'ютері вже зайнятий"],
  [/^no free ports in range (?<from>\d+)-(?<to>\d+)$/, "No free port between {from} and {to}", "Немає вільного порту між {from} і {to}"],
  [/^secret "(?<name>[^"]*)": Secret "[^"]*" not found$/, "There is no secret {name}", "Немає секрету {name}"],
  [/^config map "(?<name>[^"]*)": ConfigMap "[^"]*" not found$/, "There is no config {name}", "Немає конфігу {name}"],
  [/^key "(?<key>[^"]*)" not found in secret "(?<name>[^"]*)"$/, "Secret {name} has no key {key}", "У секреті {name} немає ключа {key}"],
  [/^key "(?<key>[^"]*)" not found in configmap "(?<name>[^"]*)"$/, "Config {name} has no key {key}", "У конфігу {name} немає ключа {key}"],
  [/^volume "(?<name>[^"]*)": host path: \w+ (?<path>.+?): (?:The system cannot find|no such file)/, "There is no folder {path} (volume {name})", "Немає теки {path} (том {name})"],
  [/^volume "(?<name>[^"]*)": host path (?<path>.+) is not a directory$/, "{path} is a file, not a folder (volume {name})", "{path} — це файл, а не тека (том {name})"],
  [/^(?<program>\S+) is not installed on computer (?<node>\S+)$/, "{program} is not installed on computer {node}", "На комп'ютері {node} не встановлено {program}"],
  [/^git (?:clone|pull|fetch|checkout) failed/, "Could not get the code from Git, see the logs", "Не вдалося отримати код із Git, подробиці в логах"],
  [/^build command failed: .*exit status (?<code>\d+)$/, "The build command ended with code {code}, see the logs", "Команда збирання завершилася з кодом {code}, подробиці в логах"],
  [/^the log file cannot be written: (?<why>[\s\S]+)$/, "The log file cannot be written: {why}", "Не вдалося записати файл логу: {why}"],
];

// By reason: [English title, Ukrainian title, ...rules for the message].
// Messages without a rule here may still have one in `messages` below.
// "CronJob.SuccessfulCreate" is only about that kind of object.
const events = {
  // instances
  Scheduled: ["Computer chosen", "Вибрано комп'ютер",
    [/^Successfully assigned \S+ to (?<node>\S+)$/, "Will run on {node}", "Працюватиме на комп'ютері {node}"]],
  FailedScheduling: ["No suitable computer", "Немає відповідного комп'ютера"],
  Started: ["Started", "Запущено",
    [/^Started process \(pid (?<pid>\d+)\)$/, "The process is running (ID {pid})", "Процес запущено (ID {pid})"]],
  Killing: ["Stopped", "Зупинено",
    [/^Stopped process$/, "The process was stopped", "Процес зупинено"]],
  BackOff: ["Restarting", "Перезапуск",
    [/^Process exited \((?<end>\w+), code (?<code>-?\d+)\), restarting in (?<d>\S+)$/, "{end}, restarting in {d}", "{end}, перезапуск через {d}"]],
  Unhealthy: ["Health check failed", "Перевірку не пройдено",
    [/^Readiness probe failed: (?<why>[\s\S]+)$/, "Not ready for visitors: {why}", "Не готовий приймати відвідувачів: {why}"],
    [/^Liveness probe failed: (?<why>[\s\S]+); restarting$/, "Stopped responding and will be restarted: {why}", "Перестав відповідати, тому буде перезапущений: {why}"]],
  OOMKilled: ["Out of memory", "Забракло пам'яті",
    [/^Out of memory: memory usage (?<used>\S+) exceeded the limit (?<limit>\S+); restarting$/, "Used {used} of memory with a limit of {limit}, restarting", "Використано {used} пам'яті за ліміту {limit}, перезапуск"]],
  Evicted: ["Computer offline", "Комп'ютер офлайн",
    [/^Evicted from unreachable node (?<node>\S+)$/, "Removed because computer {node} is offline", "Екземпляр прибрано, бо комп'ютер {node} офлайн"]],
  FailedStart: ["Could not start", "Не вдалося запустити", ...startProblems],

  // apps
  Scaled: ["Scaled", "Змінено кількість",
    [/^Scaled to (?<n>\d+) replicas$/, "Number of instances set to {n}", "Кількість екземплярів змінено на {n}"]],
  DeploymentRollback: ["Rolled back", "Відкат",
    [/^Rolled back to revision (?<rev>\d+)$/, "Back to version v{rev}", "Повернення до версії v{rev}"]],
  RolloutRestart: ["Restart requested", "Запит на перезапуск",
    [/^Rolling restart requested$/, "All instances will be restarted", "Усі екземпляри буде перезапущено"]],
  DemoCreated: ["Demo app created", "Демозастосунок створено",
    [/^Demo app deployed, reachable on port (?<port>\d+)$/, "Available on port {port}", "Доступний на порту {port}"]],
  NewReplicaSet: ["New version", "Нова версія",
    [/^Created replica set (?<rs>\S+) \(revision (?<rev>\d+)\)$/, "Created version v{rev} ({rs})", "Створено версію v{rev} ({rs})"]],
  ScalingReplicaSet: ["Changing instances", "Зміна кількості",
    [/^Scaled (?:up|down) replica set (?<rs>\S+) from (?<from>\d+) to (?<to>\d+)$/, "Instances of version {rs}: {from} → {to}", "Екземпляри версії {rs}: {from} → {to}"]],
  RolloutComplete: ["Rollout complete", "Розгортання завершено",
    [/^Revision (?<rev>\d+) is available \((?<ready>\d+)\/(?<want>\d+) ready\)$/, "Version v{rev} is running, {ready} of {want} {want|instance|instances} ready", "Версія v{rev} працює, готово {ready} з {want} {want|екземпляра|екземплярів|екземплярів}"]],
  NewCommit: ["New commit", "Новий коміт",
    [/^Deploying commit (?<commit>\S+)$/, "Deploying commit {commit}", "Розгортання коміту {commit}"]],
  ScaledUp: ["Instances added", "Додано екземпляри",
    [/^Autoscaler changed instances from (?<from>\d+) to (?<to>\d+)(?: \((?<load>.*)\))?$/, autoscaled]],
  ScaledDown: ["Instances removed", "Прибрано екземпляри",
    [/^Autoscaler changed instances from (?<from>\d+) to (?<to>\d+)(?: \((?<load>.*)\))?$/, autoscaled]],
  GitError: ["Git error", "Помилка Git"],
  SuccessfulCreate: ["New instance", "Новий екземпляр",
    [/^Created pod (?<pod>\S+) on (?<node>\S+)$/, "Created {pod} on {node}", "Створено {pod} на комп'ютері {node}"],
    [/^Created pod (?<pod>\S+)$/, "Created {pod}", "Створено {pod}"]],
  SuccessfulDelete: ["Instance removed", "Екземпляр видалено",
    [/^Deleted pod (?<pod>\S+)$/, "Removed {pod}", "Видалено {pod}"]],
  RemovedFinishedPod: ["Cleaned up", "Прибрано",
    [/^Removed Succeeded pod (?<pod>\S+)$/, "Removed {pod}, which had finished", "Прибрано {pod}: він завершив роботу"],
    [/^Removed Failed pod (?<pod>\S+)$/, "Removed {pod}, which had failed", "Прибрано {pod}: він завершився збоєм"]],
  Updating: ["Updating", "Оновлення",
    [/^Replacing (?<pod>\S+) on (?<node>\S+) with the new version$/, "Replacing {pod} on {node} with the new version", "Заміна {pod} на комп'ютері {node} новою версією"]],

  // jobs and schedules
  "CronJob.SuccessfulCreate": ["Run started", "Запуск за розкладом",
    [/^Started job (?<job>\S+)$/, "Started {job}", "Запущено {job}"]],
  ManualRun: ["Started manually", "Запущено вручну",
    [/^Started job (?<job>\S+) manually$/, "Started {job}", "Запущено {job}"]],
  JobAlreadyActive: ["Run skipped", "Запуск пропущено",
    [/^Skipped the run at (?<time>\S+) because the previous job is still running$/, "The previous run was still going at {time}", "О {time} ще тривав попередній запуск"]],
  Completed: ["Done", "Готово"],
  BackoffLimitExceeded: ["Job failed", "Збій завдання"],
  DeadlineExceeded: ["Out of time", "Час вичерпано"],

  // computers and services
  NodeReady: ["Computer online", "Комп'ютер онлайн",
    [/^Node (?<node>\S+) is ready$/, "Computer {node} is connected", "Комп'ютер {node} на зв'язку"]],
  NodeNotReady: ["Computer offline", "Комп'ютер офлайн",
    [/^Node (?<node>\S+) stopped posting heartbeats (?<d>\S+) ago$/, "No contact with computer {node} for {d}", "Комп'ютер {node} не виходить на зв'язок уже {d}"]],
  PortUnavailable: ["Port unavailable", "Порт недоступний",
    [/^Cannot listen on \S*:(?<port>\d+): (?<why>[\s\S]+)$/, "Could not open port {port}: {why}", "Не вдалося відкрити порт {port}: {why}"]],
};

function autoscaled({ from, to, load }) {
  const why = load && ` (${local(load, load.replace("CPU", "процесор").replace("memory", "пам'ять"))})`;
  return fill(local("Autoscaling: {from} → {to} {to|instance|instances}", "Автомасштабування: {from} → {to} {to|екземпляр|екземпляри|екземплярів}"), { from, to }) + (why || "");
}

const eventRules = (e) => {
  const own = `${e.involvedObject?.kind}.${e.reason}`;
  return Object.hasOwn(events, own) ? events[own] : Object.hasOwn(events, e.reason) ? events[e.reason] : null;
};

/** eventTitle({reason: "BackOff"}) → "Перезапуск"; an unknown reason stays as it is. */
export function eventTitle(e) {
  const rules = eventRules(e);
  return rules ? local(rules[0], rules[1]) : e.reason;
}

/** eventMessage({reason: "Started", message: "Started process (pid 42)"}) → "Процес запущено (ID 42)". */
export function eventMessage(e) {
  return translate(eventRules(e)?.slice(2) || [], e.message) ?? translateServerText(e.message);
}

/** Everything about an event a person may search for: what is shown and what the server (and the CLI) says. */
export function eventSearchText(e) {
  const { kind, name } = e.involvedObject;
  return fold([eventTitle(e), eventMessage(e), t(`kind.${kind}`, {}, kind), name, e.reason, e.message].join(" "));
}

/** Lower case and one kind of apostrophe, so that п'ять also finds п’ять. */
export const fold = (text) => String(text ?? "").toLowerCase().replace(/[’ʼ‘`´]/g, "'");

// ------------------------------------------------------------ reasons inside a longer message

// Lower case and without a full stop: "Не вдалося надіслати: немає відповіді вчасно".
const reasons = [
  // health check commands that take too long
  [/^exec \[(?<cmd>.*?)\]: context deadline exceeded: (?<out>\S[\s\S]*)$/, "the command {cmd} did not finish in time: {out}", "команда {cmd} не завершилася вчасно: {out}"],
  [/^exec \[(?<cmd>.*?)\]: context deadline exceeded/, "the command {cmd} did not finish in time", "команда {cmd} не завершилася вчасно"],
  // network
  [/(?:unsupported|missing) protocol scheme|^invalid port|no Host in request URL|\bin URL\b/, "the address is not valid, it must start with http:// or https://", "неправильна адреса, вона має починатися з http:// або https://"],
  [/\bdial tcp (?<addr>\S+): .*refused/, "{addr} does not accept connections", "{addr} не приймає з'єднань"],
  [/\blookup (?<host>[^\s:]+)(?: on \S+)?: (?:no such host|server misbehaving|.*name resolution)/, "{host} was not found, check the address and the internet connection", "{host} не знайдено, перевірте адресу й інтернет"],
  [/\b(?:i\/o timeout|deadline exceeded|Client\.Timeout|failed to respond|handshake timeout)/, "no answer in time", "немає відповіді вчасно"],
  [/(?:\bEOF$|connection reset by peer|forcibly closed|broken pipe)/, "the connection was closed without an answer", "з'єднання закрито без відповіді"],
  [/(?:no route to host|network is unreachable|unreachable (?:network|host))/, "the network is not available", "мережа недоступна"],
  [/\bx509: |failed to verify certificate/, "the HTTPS certificate is not trusted", "HTTPS-сертифікат не викликає довіри"],
  [/^GET (?<url>\S+) returned (?<code>\d+)$/, "{url} answered with code {code}", "{url} відповідає кодом {code}"],
  // ports
  [/(?:address already in use|Only one usage of each socket address)/, "another program already uses it", "його вже зайняла інша програма"],
  [/(?:permission denied|forbidden by its access permissions)/, "the system does not allow it", "система цього не дозволяє"],
  [/^unknown port "(?<port>[^"]*)"$/, "the app has no port called {port}", "у застосунку немає порту {port}"],
  // health check commands
  [/^exec \[(?<cmd>.*?)\]: exit status (?<code>\d+): (?<out>\S[\s\S]*)$/, "the command {cmd} ended with code {code}: {out}", "команда {cmd} завершилася з кодом {code}: {out}"],
  [/^exec \[(?<cmd>.*?)\]: exit status (?<code>\d+)/, "the command {cmd} ended with code {code}", "команда {cmd} завершилася з кодом {code}"],
  // schedules
  [/^expected (?:exactly )?(?<want>\d+)(?: to \d+)? fields, found (?<found>\d+)/, "it needs {want} parts separated by spaces, not {found}", "потрібно {want} {want|частина|частини|частин} через пробіл, а не {found}"],
  [/^failed to parse int from .*: parsing "(?<value>[^"]*)": /, "\"{value}\" is not a number", "«{value}» — не число"],
  [/^end of range \((?<value>\d+)\) above maximum \((?<max>\d+)\)/, "{value} is too large, the most is {max}", "{value} — забагато, найбільше значення {max}"],
  [/^beginning of range \((?<value>\d+)\) below minimum \((?<min>\d+)\)/, "{value} is too small, the least is {min}", "{value} — замало, найменше значення {min}"],
  [/^beginning of range \((?<from>\d+)\) beyond end of range \((?<to>\d+)\)/, "in {from}-{to} the start is after the end", "у {from}-{to} початок більший за кінець"],
  [/^step of range should be a positive number/, "the step must be greater than zero", "крок має бути більшим за нуль"],
  [/^negative number \(.*\) not allowed/, "negative numbers are not allowed", "від'ємні числа не дозволені"],
  [/^too many (?:hyphens|slashes): (?<value>.*)$/, "\"{value}\" cannot be read", "незрозумілий запис «{value}»"],
  [/^unrecognized descriptor: (?<value>.*)$/, "there is no shortcut {value}", "скорочення {value} не існує"],
  [/^failed to parse duration /, "the interval after @every is not valid", "неправильний інтервал після @every"],
  [/^provided bad location (?<value>[^\s:]+)/, "there is no time zone {value}", "часового поясу {value} не існує"],
  [/^(?:empty spec string|required)$/, "it is empty", "його не вказано"],
  [/^there is no such date$/, "there is no such date", "такої дати не буває"], // 30 February
  // YAML
  [/^json: unknown field "(?<field>[^"]*)"$/, "there is no field \"{field}\"", "поля «{field}» не існує"],
  [/\byaml: line (?<line>\d+): (?<text>.*)$/, "mistake in line {line}: {text}", "помилка в рядку {line}: {text}"],
  [/^error converting YAML to JSON: (?:yaml: )?(?<text>.*)$/, "this is not valid YAML: {text}", "це неправильний YAML: {text}"],
  [/^json: cannot unmarshal .* into Go struct field (?<field>\S+) of type/, "the field {field} has the wrong kind of value", "у поля {field} значення неправильного типу"],
];

// ------------------------------------------------------------ statuses and errors

// Statuses are short and have no full stop; errors are sentences.
const messages = [
  // instances
  [/^process exited with code 0$/, "The process finished successfully", "Процес успішно завершився"],
  [/^process exited with code (?<code>-?\d+)$/, "The process exited with code {code}", "Процес завершився з кодом {code}"],
  [/^back-off (?<d>\S+) restarting process \((?<end>\w+), exit code (?<code>-?\d+)\)$/, "{end}, waiting {d} before the restart", "{end}, пауза перед перезапуском — {d}"],
  [/^(?<start>[\s\S]+); next attempt in (?<d>\S+)$/, "{start}, next attempt in {d}", "{start}, наступна спроба через {d}"],
  ...startProblems,
  [/^fetching source code from Git$/, "Downloading the code from Git", "Завантаження коду з Git"],
  [/^building: (?<text>[\s\S]+)$/, "Building: {text}", "Збирання: {text}"],
  [/^0\/0 nodes are available/, "No computers are connected", "Жодного комп'ютера не підключено"],
  [/^0\/(?<n>\d+) nodes are available: (?<list>.+)$/, unschedulable],

  // computers, jobs, schedules, autoscaling
  [/^agent stopped posting heartbeats$/, "The computer does not respond", "Комп'ютер не виходить на зв'язок"],
  [/^Job completed successfully$/, "The job finished successfully", "Завдання успішно виконано"],
  [/^Job failed: too many failed attempts$/, "Too many failed attempts", "Забагато невдалих спроб"],
  [/^Job was running longer than its deadline$/, "The job took longer than allowed", "Завдання виконувалося довше, ніж дозволено"],
  [/^invalid schedule: (?<why>[\s\S]+)$/, "The schedule is not valid: {why}", "Неправильний розклад: {why}"],
  [/^app "(?<name>[^"]*)" not found$/, "There is no app {name}", "Застосунку {name} немає"],
  [/^waiting for usage data from running instances$/, "Waiting for the instances to report their load", "Очікування даних про навантаження екземплярів"],
  [/^set a memory request or limit to scale by memory$/, "To scale by memory, set a memory reservation or limit", "Щоб масштабувати за пам'яттю, задайте резерв або ліміт пам'яті"],

  // notifications
  [/^send failed: (?<why>[\s\S]+)$/, "Could not send: {why}", "Не вдалося надіслати: {why}"],
  [/^telegram answered (?:401|404)\b/, "Telegram does not accept the bot token. Check it.", "Telegram не приймає токен бота. Перевірте його."],
  [/^telegram answered 400\b[\s\S]*chat not found/, "Telegram cannot find this chat. Check the chat ID and write something to the bot first.", "Telegram не знаходить цей чат. Перевірте ID чату й спершу напишіть щось боту."],
  [/^telegram answered 403\b/, "The bot may not write to this chat. Write to it first, or unblock it.", "Бот не може писати в цей чат. Спершу напишіть йому або розблокуйте його."],
  [/^(?<type>discord|slack) answered (?:401|403|404|410)\b/, "{type} no longer accepts this webhook. Create a new one.", "{type} більше не приймає цей вебхук. Створіть новий."],
  [/^(?<type>telegram|discord|slack|webhook) answered (?<code>\d+): (?<text>\S[\s\S]*)$/, "{type} answered with code {code}: {text}", "{type} відповів кодом {code}: {text}"],
  [/^(?<type>telegram|discord|slack|webhook) answered (?<code>\d+)/, "{type} answered with code {code}.", "{type} відповів кодом {code}."],
  [/^cannot decrypt value|^ciphertext too short$/, "A saved secret cannot be read: the encryption key was replaced. Enter it again.", "Не вдалося прочитати збережений секрет: ключ шифрування замінено. Введіть його ще раз."],

  // access and accounts
  [/^(?:forbidden: )?\S+ may not [\w-]+ \S+ /, "access.forbidden"],
  [/^built-in roles cannot be changed or deleted/, "Built-in roles cannot be changed or deleted. Create your own role instead.", "Вбудовані ролі не можна змінювати чи видаляти. Створіть власну роль."],
  [/^connect with https:\/\//, "Open this page with https://. Plain http:// works only on the computer running flotilla.", "Відкрийте цю сторінку через https://. Звичайний http:// працює лише на комп'ютері з flotilla."],
  [/^authentication required$/, "auth.sessionExpired"],
  [/^wrong user name or password$/, "auth.wrong"],
  [/^this account is disabled$/, "auth.disabled"],
  [/^password must be at least (?<n>\d+) characters$/, "auth.tooShort"],
  [/^names must be 1-40 lower case letters/, "auth.badName"],
  [/^this name is already taken$/, "auth.nameTaken"],
  [/^too many failed attempts/, "auth.tooMany"],
  [/^this invite link is invalid/, "join.invalid"],
  [/^this is the last cluster admin/, "access.lastAdmin"],
  [/^the role "(?<role>[^"]*)" allows more than you may do yourself/, "The role {role} gives more rights than you have, so you cannot give it to others.", "Роль «{role}» дає більше прав, ніж маєте ви, тож надати її іншим ви не можете."],
  [/^forbidden: this would give more rights than you have yourself$/, "You cannot give more rights than you have yourself.", "Не можна надати більше прав, ніж маєте ви самі."],
  [/^\w+:(?<name>\S+) may do more than you, so you cannot get access to it$/, "The account {name} has more rights than you, so you cannot get access to it.", "Акаунт {name} має більше прав, ніж ви, тож отримати доступ до нього ви не можете."],
  [/^the first account can only be created on the computer running flotilla$/, "auth.setupLocalOnly"],
  [/^an account already exists$/, "The first account already exists. Sign in with it.", "Перший акаунт уже створено. Увійдіть у нього."],
  [/^no account has been created yet$/, "No account has been created yet.", "Жодного акаунта ще не створено."],
  [/^only user accounts have a password$/, "Only user accounts have a password.", "Пароль мають лише акаунти користувачів."],
  [/^unknown role "(?<name>[^"]*)"$/, "There is no role {name}.", "Ролі {name} не існує."],
  [/^you cannot disable your own account$/, "You cannot turn off your own account.", "Не можна вимкнути власний акаунт."],
  [/^you cannot delete your own account$/, "You cannot delete your own account.", "Не можна видалити власний акаунт."],

  // objects
  [/^(?<kind>[A-Z]\w*) "(?<name>[^"]*)" already exists$/, "{kind} {name} already exists.", "{kind} {name} уже існує."],
  [/^(?<kind>[A-Z]\w*) "(?<name>[^"]*)" not found$/, "{kind} {name} was not found.", "{kind} {name} не знайдено."],
  [/^not found$/, "Not found.", "Не знайдено."],
  [/\bUID mismatch: /, "This was replaced by a new object. Reload the page.", "Цей об'єкт уже замінено новим. Оновіть сторінку."],
  [/\bconflict: object was modified/, "Someone changed this a moment ago. Try again.", "Хтось щойно це змінив. Спробуйте ще раз."],
  [/^object name is required$/, "Enter a name.", "Введіть назву."],
  [/\binvalid cpu quantity "(?<value>[^"]*)"/, "\"{value}\" is not an amount of CPU. Examples: 500m, 0.5, 2.", "«{value}» — неправильна кількість процесора. Приклади: 500m, 0.5, 2."],
  [/\binvalid memory quantity "(?<value>[^"]*)"/, "\"{value}\" is not an amount of memory. Examples: 256Mi, 1Gi.", "«{value}» — неправильний обсяг пам'яті. Приклади: 256Mi, 1Gi."],
  [/^invalid object: (?<list>[\s\S]+)$/, ({ list }) => list.split("; ").map(problem).join("; ")],
  [/^the manifest is empty$/, "There is nothing to apply: the YAML is empty.", "Немає чого застосовувати: YAML порожній."],
  [/^document (?<n>\d+): missing kind$/, "Part {n} of the YAML does not say what it is: add \"kind\".", "У частині {n} не вказано, що це: додайте kind."],
  [/^(?:document (?<n>\d+): )?unknown kind:? "(?<value>[^"]*)"$/, "flotilla does not know the kind \"{value}\".", "flotilla не знає виду об'єктів «{value}» (kind)."],
  [/^document (?<n>\d+)(?: \((?<obj>\w+)\))?: (?<why>[\s\S]+)$/, ({ n, obj, why }) => `${local("Part", "Частина")} ${n}${obj ? ` (${obj})` : ""}: ${why}`],

  // apps, instances, computers
  [/^replicas must not be negative$/, "The number of instances cannot be negative.", "Кількість екземплярів не може бути від'ємною."],
  [/^no matching revision found in rollout history$/, "There is no such version in the history.", "Такої версії в історії немає."],
  [/^pod \S+ is not scheduled yet$/, "This instance is still waiting for a computer, so there are no logs yet.", "Екземпляр ще очікує на комп'ютер, тому логів поки немає."],
  [/^no logs for pod /, "logs.empty"],
  [/^node (?<name>\S+) is not reachable$/, "No contact with computer {name}.", "Немає зв'язку з комп'ютером {name}."],
  [/^the agent on computer (?<name>\S+) has an old cluster token/, "The computer {name} still has the old cluster token. Restart flotilla there with the new one (Settings → Computers).",
    "Комп'ютер {name} досі має старий токен кластера. Перезапустіть там flotilla з новим токеном (Налаштування → Комп'ютери)."],
  [/^Get "https?:\/\/[^"]*": /, "No contact with the computer this instance runs on.", "Немає зв'язку з комп'ютером, на якому працює екземпляр."],
  [/^the demo app is already running$/, "The demo app is already running.", "Демозастосунок уже працює."],
  [/^the demo app is not available$/, "The demo app is not available here.", "Демозастосунок тут недоступний."],
  [/^no free port between (?<from>\d+) and (?<to>\d+)$/, "No free port between {from} and {to}.", "Немає вільного порту між {from} і {to}."],
  [/^internal server error$/, "Something went wrong inside flotilla. Try again.", "Усередині flotilla сталася помилка. Спробуйте ще раз."],

  // Git
  [/^this app is not deployed from Git$/, "This app is not deployed from Git.", "Цей застосунок розгорнуто не з Git."],
  [/^branch "(?<branch>[^"]*)" not found in /, "The repository has no branch {branch}.", "У репозиторії немає гілки {branch}."],
  [/^cannot run git /, "Git is not installed on the computer running flotilla.", "На комп'ютері з flotilla не встановлено Git."],
  [/^git ls-remote failed: [\s\S]*(?:Could not resolve host|Failed to connect|Could not connect|timed out|Connection (?:refused|was reset))/, "No contact with the Git server. Check the address and the internet connection.", "Немає зв'язку з Git-сервером. Перевірте адресу й інтернет."],
  [/^git ls-remote failed: [\s\S]*(?:could not read Username|prompts disabled|Authentication failed|[Rr]epository [\s\S]*not found|Invalid username|access rights)/, "The repository was not found or is private. Check the address.", "Репозиторій не знайдено або він приватний. Перевірте адресу."],
  [/^git ls-remote failed: [\s\S]*(?:not appear to be a git repository|not a git repository|unable to access)/, "There is no Git repository at this address.", "За цією адресою немає Git-репозиторію."],
  [/^git ls-remote failed: (?<text>[\s\S]+)$/, "Git reported an error: {text}", "Git повідомив про помилку: {text}"],
];

/**
 * translateServerText("password must be at least 8 characters")
 *   → "Пароль має містити щонайменше 8 символів."
 * for the status message of an object or an API error.
 */
export function translateServerText(text) {
  return text ? translate(messages, String(text)) ?? text : text;
}

// Why an instance fits on no computer: the text for one computer, and the
// part of the sentence for several.
const MISFITS = {
  "node(s) not ready": [
    ["The computer is offline", "{n} {n|is|are} offline"],
    ["Комп'ютер офлайн", "{n} офлайн"]],
  "node(s) unschedulable": [
    ["The computer is paused", "{n} {n|is|are} paused"],
    ["Комп'ютер призупинено", "{n} призупинено"]],
  "node(s) didn't match node selector": [
    ["The computer does not have the required labels", "{n} {n|lacks|lack} the required labels"],
    ["На комп'ютері немає потрібних міток", "на {n} немає потрібних міток"]],
  "insufficient cpu": [
    ["The computer does not have enough free CPU", "{n} {n|lacks|lack} free CPU"],
    ["На комп'ютері бракує ресурсів процесора", "на {n} бракує ресурсів процесора"]],
  "insufficient memory": [
    ["The computer does not have enough free memory", "{n} {n|lacks|lack} free memory"],
    ["На комп'ютері бракує вільної пам'яті", "на {n} бракує вільної пам'яті"]],
  "node(s) didn't have free ports": [
    ["The port is already taken on the computer", "the port is taken on {n}"],
    ["Потрібний порт на комп'ютері вже зайнятий", "на {n} зайнятий потрібний порт"]],
};

// "0/3 nodes are available: 1 node(s) not ready, 2 insufficient memory"
function unschedulable({ n, list }) {
  const parts = [];
  for (const item of list.split(", ")) {
    const [, count, reason] = /^(\d+) (.+)$/.exec(item) || [];
    if (!Object.hasOwn(MISFITS, reason ?? "")) return undefined;
    parts.push({ count, texts: local(...MISFITS[reason]) });
  }
  if (n === "1") return parts[0].texts[0];
  return fill(local("None of the {n} computers fits: {list}", "Жоден із {n} {n|комп'ютера|комп'ютерів|комп'ютерів} не підходить: {list}"), {
    n, list: parts.map(({ count, texts }) => fill(texts[1], { n: count })).join(", "),
  });
}

// ------------------------------------------------------------ rejected objects

// Problems people can cause with a form get a sentence of their own.
const formProblems = [
  [/^metadata\.name: required$/, "Enter a name", "Введіть назву"],
  [/[^x]ec\.command: required$/, "Enter the command to run", "Введіть команду для запуску"],
  [/^spec: telegramToken and telegramChatID are required for Telegram$/, "Enter the bot token and the chat ID", "Введіть токен бота та ID чату"],
  [/^spec\.url: a valid http\(s\) URL is required$/, "Enter an address that starts with http:// or https://", "Введіть адресу, яка починається з http:// або https://"],
  [/^spec: target percentages must be between (?<min>\d+) and (?<max>\d+)$/, "The target load must be between {min} and {max}%", "Бажане навантаження має бути від {min} до {max}%"],
  [/\.source\.git\.url: a repository URL is required$/, "Enter the repository URL", "Введіть адресу репозиторію"],
  [/\.source\.git\.subdir: must stay inside the repository$/, "The subfolder must be inside the repository", "Підтека має бути всередині репозиторію"],
  [/\.resources: memory request must not exceed the limit$/, "The reserved memory is larger than the memory limit", "Резерв пам'яті більший за ліміт пам'яті"],
  [/\.resources: CPU request must not exceed the limit$/, "The reserved CPU is larger than the CPU limit", "Резерв процесора більший за ліміт процесора"],
  [/^data: invalid key "(?<key>[^"]*)"$/, "\"{key}\" cannot be a key: slashes are not allowed", "«{key}» не може бути ключем: скісні риски не дозволені"],
];

// The label of the form field an object's field belongs to.
const FIELDS = [
  [/^metadata\.name$/, "form.name"], [/^spec\.schedule$/, "jobs.schedule"], [/^spec\.replicas$/, "form.replicas"],
  [/^spec\.minReplicas$/, "hpa.min"], [/^spec\.maxReplicas$/, "hpa.max"], [/^spec\.ports\[\d+\]\.port$/, "services.port"],
  [/^spec\.rules\[\d+\]\.host$/, "routes.host"], [/\.backoffLimit$/, "jobs.retries"],
];

// What is wrong with a field; the English texts of the server are fine as they are.
const problems = [
  [/^required$/, null, "обов'язкове поле"],
  [/^required \(e\.g\. (?<list>.*)\)$/, null, ({ list }) => `обов'язкове поле (напр. ${orList(list)})`],
  [/^required \(name of the deployment to scale\)$/, null, "обов'язкове поле (назва застосунку)"],
  [/^required when a service has more than one port$/, null, "потрібна назва, бо портів кілька"],
  [/^(?:project names )?must be at most (?<n>\d+) characters$/, null, "щонайбільше {n} {n|символ|символи|символів}"],
  [/^"(?<value>[^"]*)" must consist of lower case alphanumerics/, null, "«{value}» не підходить — дозволені малі латинські літери, цифри, дефіси й крапки, а на початку й у кінці — літера чи цифра"],
  [/^"(?<value>[^"]*)" must be a lower case alphanumeric name(?: of at most (?<n>\d+) characters)?$/, null, "«{value}» не підходить — дозволені малі латинські літери, цифри й дефіси"],
  [/^invalid key "(?<value>[^"]*)"$/, null, "неправильний ключ «{value}»"],
  [/^invalid value "(?<value>[^"]*)" for key "(?<key>[^"]*)"$/, null, "неправильне значення «{value}» для ключа {key}"],
  [/^invalid environment variable name "(?<value>[^"]*)"$/, null, "«{value}» не може бути назвою змінної"],
  [/^invalid percentage "(?<value>[^"]*)"$/, null, "«{value}» — неправильний відсоток"],
  [/^invalid value "(?<value>[^"]*)": must be a non-negative integer or percentage$/, null, "«{value}» — потрібне ціле число від 0 або відсоток"],
  [/ does not match template labels /, null, "мітки не збігаються з мітками в template"],
  [/^field is immutable$/, null, "це поле не можна змінити після створення"],
  [/^must be between (?<min>\d+) and (?<max>\d+)$/, null, "має бути від {min} до {max}"],
  [/^must be at least (?<n>\d+)$/, null, "має бути не менше ніж {n}"],
  [/^must be at most (?<n>\d+)$/, null, "має бути не більше ніж {n}"],
  [/^must be >= minReplicas$/, null, "не може бути меншим за мінімум"],
  [/^must not be negative$/, null, "не може бути від'ємним"],
  [/^must be (?<list>[\w-]+(?:, [\w-]+)* or [\w-]+)$/, null, ({ list }) => `має бути ${orList(list)}`],
  [/^jobs must use OnFailure or Never$/, null, "для завдань підходить лише OnFailure або Never"],
  [/^duplicate port name "(?<value>[^"]*)"$/, null, "назва порту {value} повторюється"],
  [/^duplicate port (?<value>\d+)$/, null, "порт {value} повторюється"],
  [/^duplicate volume "(?<value>[^"]*)"$/, null, "том {value} повторюється"],
  [/^port is required$/, null, "вкажіть порт"],
  [/^port (?<value>-?\d+) out of range$/, null, "порт {value} має бути від 1 до 65535"],
  [/^port "(?<value>[^"]*)" is not declared in spec\.ports$/, null, "порту {value} немає в spec.ports"],
  [/^exactly one of (?<list>.*) must be set$/, null, ({ list }) => `вкажіть щось одне: ${orList(list)}`],
  [/^set exactly one of (?<list>.*)$/, null, ({ list }) => `вкажіть щось одне: ${orList(list)}`],
  [/^set either value or exactly one valueFrom source$/, null, "вкажіть щось одне: value або valueFrom"],
  [/^timing values must be positive$/, null, "усі інтервали мають бути додатними"],
  [/^"(?<value>[^"]*)" is reserved$/, null, "назва {value} зайнята самою flotilla"],
  [/^at least one port is required$/, null, "потрібен хоча б один порт"],
  [/^at least one path is required$/, null, "потрібен хоча б один шлях"],
  [/^at least one rule is required$/, null, "потрібне хоча б одне правило"],
  [/^at least one subject is required$/, null, "вкажіть, кому надати роль"],
  [/^verbs and resources are required$/, null, "вкажіть verbs і resources"],
  [/^name and key are required$/, null, "вкажіть name і key"],
  [/^git is required$/, null, "вкажіть git"],
  [/^unknown verb "(?<value>[^"]*)" \(allowed: (?<list>.*)\)$/, null, ({ value, list }) => `дії «${value}» не існує (дозволені: ${orList(list)})`],
  [/^unknown resource "(?<value>[^"]*)"$/, null, "ресурсу «{value}» не існує"],
  [/^unknown event "(?<value>[^"]*)" \(allowed: (?<list>.*)\)$/, null, "події «{value}» не існує (дозволені: {list})"],
  [/^"(?<value>[^"]*)" is not a host name$/, null, "«{value}» не схоже на домен"],
];

const orList = (list) => list.replace(" or ", " або ");

// One problem of a rejected object: "spec.replicas: must not be negative".
function problem(text) {
  const own = translate(formProblems, text);
  if (own !== undefined) return own;
  const [, path, what] = /^([\w.[\]/-]+): ([\s\S]+)$/.exec(text) || [];
  if (!path) return text;
  const field = FIELDS.find(([pattern]) => pattern.test(path));
  return `${field ? t(field[1]) : path}: ${translate(problems, what) ?? translate(reasons, what) ?? what}`;
}

// ------------------------------------------------------------ audit log and versions

const details = [
  [/^to version (?<rev>\d+)$/, "to version v{rev}", "до версії v{rev}"],
  [/^commit (?<commit>\w+)$/, null, "коміт {commit}"],
  [/^started (?<name>\S+)$/, null, "запущено {name}"],
  [/^role: (?<role>\S+)$/, "role: {role}", "роль: {role}"],
  [/^turned off$/, null, "вимкнено"],
  [/^turned on$/, null, "увімкнено"],
  [/^new password$/, null, "новий пароль"],
  [/^no account with this name$/, null, "немає акаунта з таким ім'ям"],
  // deployment/web created, service/web unchanged
  [/^(?<all>[a-z]+\/\S+ (?:created|configured|unchanged|failed)(?:, [\s\S]*)?)$/,
    ({ all }) => all.replace(/ (created|configured|unchanged|failed)(?=,|$)/g, (_, action) => " " + t(`form.result.${action}`))],
];

// The rest are changed fields: "replicas: 2 → 3, env MODE: a → b, +2 more", or
// "telegramToken changed" where values are secret. First the changes that read
// better as a word than as "before → after".
const switches = [
  [/^(?:suspend|unschedulable): \S+ → true$/, "paused", "призупинено"],
  [/^(?:suspend|unschedulable): true → \S+$/, "resumed", "відновлено"],
  [/^source\.git\.pollIntervalSeconds: — → \S+$/, "automatic deployment turned on", "автоматичне розгортання ввімкнено"],
  [/^source\.git\.pollIntervalSeconds: \S+ → —$/, "automatic deployment turned off", "автоматичне розгортання вимкнено"],
  [/^disabled changed$/, "turned on or off", "увімкнено або вимкнено"],
  [/^subjects (?<name>\S+)\.kind: — → \S+$/, "added {name}", "додано {name}"],
  [/^subjects (?<name>\S+)\.kind: \S+ → —$/, "removed {name}", "прибрано {name}"],
];

// The other fields, by their path in the object, named as in the forms. Fields
// that only YAML has keep their names.
const fields = [
  [/^replicas$/, "instances", "екземпляри"],
  [/^(?:command|args)\[\d+\]$/, "command", "команда"],
  [/^workingDir$/, "working folder", "робоча тека"],
  [/^env (?<name>\w+)$/, "variable {name}", "змінна {name}"],
  [/^env (?<name>\w+)\.valueFrom\.configMapKeyRef\.name$/, "variable {name} from config", "змінна {name} з конфігу"],
  [/^env (?<name>\w+)\.valueFrom\.secretKeyRef\.name$/, "variable {name} from secret", "змінна {name} із секрету"],
  [/^env (?<name>\w+)\.valueFrom\.\w+\.key$/, "key of variable {name}", "ключ змінної {name}"],
  [/^envFrom\[\d+\]\.configMapRef\.name$/, "all values from config", "усі значення з конфігу"],
  [/^envFrom\[\d+\]\.secretRef\.name$/, "all values from secret", "усі значення із секрету"],
  [/^volumes (?<name>[\w-]+)\.hostPath$/, "folder {name}", "тека {name}"],
  [/^volumes (?<name>[\w-]+)\.configMap$/, "folder {name} from config", "тека {name} з конфігу"],
  [/^volumes (?<name>[\w-]+)\.secret$/, "folder {name} from secret", "тека {name} із секрету"],
  [/^resources\.requests\.cpu$/, "reserved CPU", "резерв процесора"],
  [/^resources\.requests\.memory$/, "reserved memory", "резерв пам'яті"],
  [/^resources\.limits\.cpu$/, "CPU limit", "ліміт процесора"],
  [/^resources\.limits\.memory$/, "memory limit", "ліміт пам'яті"],
  [/^(?:liveness|readiness)Probe\.httpGet\.path$/, "page to check", "сторінка для перевірки"],
  [/^(?:liveness|readiness)Probe\.\w+\.port$/, "port to check", "порт для перевірки"],
  [/^(?:liveness|readiness)Probe\.exec\.command\[\d+\]$/, "command to check", "команда для перевірки"],
  [/^(?:liveness|readiness)Probe\.initialDelaySeconds$/, "first check after", "перша перевірка через"],
  [/^(?:liveness|readiness)Probe\.periodSeconds$/, "check every", "перевіряти раз на"],
  [/^(?:liveness|readiness)Probe\.timeoutSeconds$/, "wait for an answer", "чекати на відповідь"],
  [/^(?:liveness|readiness)Probe\.failureThreshold$/, "failed checks in a row", "невдалих перевірок поспіль"],
  [/^(?:liveness|readiness)Probe\.successThreshold$/, "successful checks in a row", "успішних перевірок поспіль"],
  [/^source\.git\.url$/, "repository URL", "адреса репозиторію"],
  [/^source\.git\.branch$/, "branch", "гілка"],
  [/^source\.git\.commit$/, "commit", "коміт"],
  [/^source\.git\.subdir$/, "subfolder", "підтека"],
  [/^source\.git\.build$/, "build command", "команда збирання"],
  [/^source\.git\.pollIntervalSeconds$/, "check for new commits every", "перевіряти нові коміти раз на"],
  [/^nodeSelector\.(?<name>.+)$/, "only computers with label {name}", "лише комп'ютери з міткою {name}"],
  [/^restartPolicy$/, "when the program stops", "коли програма зупиниться"],
  [/^strategy\.type$/, "how to update", "як оновлювати"],
  [/^strategy\.rollingUpdate\.maxSurge$/, "extra instances during an update", "додаткових екземплярів під час оновлення"],
  [/^strategy\.rollingUpdate\.maxUnavailable$/, "instances that may be down during an update", "скільки екземплярів можна зупинити під час оновлення"],
  [/^minReplicas$/, "minimum instances", "мінімум екземплярів"],
  [/^maxReplicas$/, "maximum instances", "максимум екземплярів"],
  [/^targetCPUPercent$/, "target CPU, %", "бажане навантаження процесора, %"],
  [/^targetMemoryPercent$/, "target memory, %", "бажане використання пам'яті, %"],
  [/^schedule$/, "schedule", "розклад"],
  [/^concurrencyPolicy$/, "if the previous run is still going", "якщо попередній запуск ще триває"],
  [/^backoffLimit$/, "retries", "повторні спроби"],
  [/^successfulJobsHistoryLimit$/, "successful runs to keep", "скільки успішних запусків зберігати"],
  [/^failedJobsHistoryLimit$/, "failed runs to keep", "скільки невдалих запусків зберігати"],
  [/^ports(?:\[\d+\]| [\w-]+)\.(?:port|hostPort)$/, "port", "порт"],
  [/^ports(?:\[\d+\]| [\w-]+)\.targetPort$/, "instance port", "порт екземпляра"],
  [/^selector\.(?<name>.+)$/, "instance label {name}", "мітка екземплярів {name}"],
  [/^rules\[\d+\]\.host$/, "host name", "домен"],
  [/^rules\[\d+\]\.paths\[\d+\]\.path$/, "path", "шлях"],
  [/^rules\[\d+\]\.paths\[\d+\]\.service$/, "service", "сервіс"],
  [/^rules\[\d+\]\.paths\[\d+\]\.port$/, "port", "порт"],
  [/^rules\[\d+\]\.paths\[\d+\]\.stripPrefix$/, "strip path", "прибрати шлях"],
  [/^rules\[\d+\]\.resources\[\d+\]$/, "what the role applies to", "на що діє роль"],
  [/^rules\[\d+\]\.verbs\[\d+\]$/, "allowed actions", "дозволені дії"],
  [/^role$/, "role", "роль"],
  [/^description$/, "description", "опис"],
  [/^color$/, "color", "колір"],
  [/^url$/, "address", "адреса"],
  [/^telegramToken$/, "bot token", "токен бота"],
  [/^telegramChatID$/, "chat ID", "ID чату"],
  [/^events\[\d+\]$/, "when to notify", "коли повідомляти"],
  [/^labels\.flotilla\.io\/project$/, "project", "проєкт"],
  [/^labels\.(?<name>.+)$/, "label {name}", "мітка {name}"],
];

// Fields whose values have names in the forms.
const options = { restartPolicy: "form.restart.", "strategy.type": "form.strategy.", concurrencyPolicy: "jobs.concurrency.", role: "role." };

// Values may contain ", " too, so a part ends only where the next one begins.
const NEXT_PART = /, (?=\+\d+ more$|[^\s,:→]+(?: [^\s,:→]+)?(?:: [^→]* → | changed(?:,|$)))/;

function change(part, own) {
  const [, n] = /^\+(\d+) more$/.exec(part) || [];
  if (n) return fill(local("{n} more {n|change|changes}", "ще {n} {n|зміна|зміни|змін}"), { n });
  const [, path, rest] = /^(.+?)(: [\s\S]* → [\s\S]*| changed)$/.exec(part) || [];
  if (!path) return part;
  const word = own ? undefined : translate(switches, part);
  if (word !== undefined) return word;
  const field = path.replace(/^jobTemplate\.spec\.(?:template\.spec\.)?/, "");
  const name = own ? undefined : translate(fields, field);
  if (rest === " changed") return (name ?? path) + local(" changed", ": змінено");
  if (name === undefined) return part;
  if (options[field]) return name + rest.replace(/[\w-]+/g, (value) => t(options[field] + value, {}, value));
  if (field.endsWith("Seconds")) return name + rest.replace(/\d+/g, fmtDuration);
  if (/^: (?:—|true|false) → (?:—|true|false)$/.test(rest)) return name + rest.replace("true", local("yes", "так")).replace("false", local("no", "ні"));
  return name + rest;
}

/**
 * auditDetail("replicas: 2 → 3", "deployments") → "екземпляри: 2 → 3".
 * The keys of configs and secrets are people's own words, so they stay.
 */
export function auditDetail(text, resource) {
  if (!text) return "";
  const own = resource === "configmaps" || resource === "secrets";
  const known = own ? undefined : translate(details, text);
  if (known !== undefined) return known;
  const parts = text.split(NEXT_PART);
  // another way to update brings its own settings along
  const method = !own && parts.some((part) => part.startsWith("strategy.type: "));
  const shown = method ? parts.filter((part) => !part.startsWith("strategy.rollingUpdate.")) : parts;
  return [...new Set(shown.map((part) => change(part, own)))].join(", ");
}

const notes = [
  [/^demo app$/, "demo app", "демозастосунок"],
  [/^commit (?<commit>\w+) \(automatic\)$/, null, "коміт {commit} (автоматично)"],
  [/^commit (?<commit>\w+) \(manual\)$/, null, "коміт {commit} (вручну)"],
];

/** The note of an app's version: notes written by flotilla are translated, people's own are not. */
export function changeNote(text) {
  for (const key of ["form.defaultChangeNote", "templates.created"]) {
    if (text === dict.en[key] || text === dict.uk[key]) return t(key);
  }
  return text ? translate(notes, text) ?? text : text;
}

/** For tests: every table of rules, to check that both languages use the same groups. */
export const tables = { reasons, messages, formProblems, problems, details, switches, fields, notes, events: Object.values(events).flatMap((e) => e.slice(2)) };
export const eventReasons = Object.keys(events);

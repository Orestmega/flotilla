// Translations (Ukrainian and English).
import { extra } from "./i18n-extra.js";
import { accessText } from "./i18n-access.js";
import { ui } from "./i18n-ui.js";

export const languages = [["uk", "Українська"], ["en", "English"]];

/** Every text by language; views use t(), only tests and i18n-events.js look inside. */
export const dict = {
  en: {
    "common.copied": "Copied to clipboard",
    "common.copyFailed": "Could not copy",
    "common.copy": "Copy",
    "common.close": "Close",
    "common.cancel": "Cancel",
    "common.confirm": "Confirm",
    "common.live": "live",
    "common.reconnecting": "reconnecting…",
    "common.notFound": "Page not found",
    "common.serverUnreachable": "Cannot reach flotilla. Is it still running?",
    "common.serverError": "The server answered with an error (code {code}).",
    "common.retryHint": "Start flotilla and this page opens by itself.",
    "common.loading": "Loading…",
    "common.search": "Search…",
    "common.all": "All",
    "common.edit": "Edit",
    "common.delete": "Delete",

    "time.now": "just now", "time.s": "{n} s ago", "time.m": "{n} min ago", "time.h": "{n} h ago", "time.d": "{n} {n|day|days} ago",
    "dur.s": "{n} s", "dur.m": "{n} min", "dur.h": "{n} h", "dur.d": "{n} {n|day|days}",
    "unit.GB": "GB", "unit.MB": "MB", "unit.KB": "KB", "unit.B": "B",

    "nav.overview": "Overview", "nav.apps": "Apps", "nav.pods": "Instances", "nav.services": "Services",
    "nav.nodes": "Computers", "nav.events": "Events", "nav.settings": "Settings", "nav.logout": "Log out",

    "auth.sessionExpired": "Your session has expired. Please log in again.",
    "auth.create": "Create password and continue",
    "auth.login": "Log in",
    "auth.mismatch": "The passwords do not match.",
    "auth.tooShort": "The password must be at least {n} {n|character|characters} long.",
    "auth.wrong": "Wrong password.",
    "auth.tooMany": "Too many attempts. Please wait a bit and try again.",
    "auth.newPassword": "New password",
    "auth.password": "Password",
    "auth.repeat": "Repeat password",
    "auth.welcome": "Welcome to flotilla",
    "auth.signIn": "Log in",
    "auth.setupHint": "Choose a password for the dashboard. You will need it every time you open flotilla in a new browser.",
    "auth.loginHint": "Enter the dashboard password.",
    "auth.setupLocalOnly": "No password has been set yet. For security, open this page on the computer where flotilla is running to choose one.",
    "auth.forgot": "Forgot it? Run \"flotilla reset-password\".",

    "status.app.healthy": "Healthy", "status.app.updating": "Updating", "status.app.degraded": "Not all running", "status.app.stopped": "Stopped",
    "status.pod.Running": "Running", "status.pod.Starting": "Starting", "status.pod.Pending": "Waiting",
    "status.pod.Unschedulable": "No room", "status.pod.CrashLoopBackOff": "Keeps crashing", "status.pod.Terminating": "Stopping",
    "status.pod.Succeeded": "Finished", "status.pod.Failed": "Failed", "status.pod.StartError": "Cannot start",
    "status.node.Ready": "Online", "status.node.NotReady": "Offline", "status.node.Cordoned": "Paused",

    "events.none": "No events yet.", "events.when": "When", "events.type": "Type", "events.reason": "What",
    "events.object": "Object", "events.message": "Details", "events.warning": "Warning", "events.normal": "Info",
    "events.subtitle": "Everything that happened recently: starts, restarts, failures, rollouts.",
    "events.allTypes": "All types", "events.onlyWarnings": "Only warnings", "events.allObjects": "All objects",

    "kind.Deployment": "App", "kind.Pod": "Instance", "kind.Service": "Service", "kind.Node": "Computer", "kind.ReplicaSet": "Version",

    "logs.connecting": "connecting…", "logs.streaming": "live", "logs.ended": "stream ended", "logs.lost": "connection lost",
    "logs.follow": "Follow", "logs.wrap": "Wrap lines", "logs.download": "Download", "logs.reload": "Reload", "logs.title": "Logs: {name}",

    "overview.title": "Overview",
    "overview.subtitle": "The state of your apps and computers at a glance.",
    "overview.demoStarted": "Demo app is starting. It will be available on port {port}.",
    "overview.launchDemo": "Launch the demo app",
    "overview.welcomeTitle": "👋 Welcome! flotilla runs your programs and looks after them.",
    "overview.welcomeText": "Tell flotilla which program to run and how many copies you need. It starts them, restarts them if they crash, updates them without downtime and shares visitors between the copies.",
    "overview.step1": "Launch the demo app to see it in action (takes a few seconds).",
    "overview.step2": "Open it, then try scaling it, restarting it or changing its version.",
    "overview.step3": "When you are ready, add your own program: a website, a bot, an API, a script…",
    "overview.createOwn": "Add my own app",
    "overview.appsHealthy": "apps healthy",
    "overview.podsReady": "instances running",
    "overview.nodesReady": "computers online",
    "overview.services": "services",
    "overview.nodeDown": "Computer {name} is offline. Its apps are being moved to other computers.",
    "overview.podProblem": "{name} ({app}): {status}",
    "overview.attention": "Needs attention",
    "overview.restarts": "{n} {n|restart|restarts}",
    "overview.recentEvents": "Recent events",

    "apps.new": "New app",
    "apps.subtitle": "Programs flotilla keeps running. Each app can run several identical instances.",
    "apps.empty": "No apps yet.",
    "apps.name": "Name", "apps.status": "Status", "apps.instances": "Instances", "apps.version": "Version",
    "apps.address": "Address", "apps.updated": "Last change", "apps.revisionN": "v{n}",
    "apps.notFound": "This app does not exist (any more).",
    "apps.tabOverview": "Overview", "apps.tabHistory": "Versions", "apps.tabEvents": "Events",
    "apps.open": "Open", "apps.restart": "Restart",
    "apps.instancesTitle": "Instances", "apps.noInstances": "No instances are running. Increase the number of instances to start some.",
    "apps.settings": "Settings", "apps.created": "Created",
    "apps.historyHint": "Every change to an app creates a new version. If something goes wrong, roll back to a previous version in one click.",
    "apps.when": "When", "apps.changeNote": "Change note", "apps.current": "current", "apps.rollback": "Roll back",
    "apps.yamlHint": "The full description of this app in YAML. You can copy it to save or share the configuration.",
    "apps.editYaml": "Edit as YAML",
    "apps.updating": "Updating to version v{rev}: {updated} of {want} {want|instance|instances} updated, {ready} ready. Old instances keep serving until the new ones are ready.",
    "apps.degraded": "{ready} of {want} {want|instance is|instances are} ready. flotilla is trying to fix this; check the instances below.",
    "apps.restartConfirm": "Restart all instances of {name}? They are replaced one by one, so the app stays available.",
    "apps.restarting": "Restarting…",
    "apps.rollbackConfirm": "Roll {name} back to version v{rev}? Instances are replaced one by one.",
    "apps.rollingBack": "Rolling back to v{rev}…",
    "apps.deleteTitle": "Delete app",
    "apps.deleteConfirm": "Delete {name}? All its instances will be stopped. This cannot be undone.",
    "apps.deleteServices": "Also delete its {n|service|services} ({names})",
    "apps.deleted": "{name} deleted",

    "pods.name": "Name", "pods.status": "Status", "pods.restarts": "Restarts", "pods.node": "Computer",
    "pods.address": "Address", "pods.age": "Started", "pods.logs": "Logs", "pods.waiting": "waiting for a computer",
    "pods.subtitle": "Every running copy of every app. Each instance is one process on one computer.",
    "pods.filterAll": "All", "pods.filterRunning": "Running", "pods.filterProblems": "With problems", "pods.filterPending": "Waiting",
    "pods.allNodes": "All computers", "pods.empty": "No instances are running.", "pods.app": "App",
    "pods.restart": "Restart", "pods.gone": "This instance no longer exists. Its app may have replaced it with a new one.",
    "pods.pid": "Process ID", "pods.started": "Process started", "pods.lastExit": "Last exit code", "pods.created": "Created",
    "pods.restartConfirm": "Restart {name}? It will be stopped and a fresh instance will take its place.",
    "pods.restarting": "Restarting instance…",

    "form.healthNone": "No health check", "form.healthTcp": "Port accepts connections", "form.healthHttp": "Web page answers (HTTP)",
    "form.healthKeep": "Custom (keep current)", "form.healthExec": "command {cmd}",
    "form.command": "Command", "form.workingDir": "Working folder", "form.ports": "Ports", "form.health": "Health check",
    "form.restartPolicy": "When the program stops",
    "form.restart.Always": "Always start it again", "form.restart.OnFailure": "Start again only if it failed", "form.restart.Never": "Do not start it again",
    "form.resources": "Reserved resources",
    "form.strategy": "How to update",
    "form.strategy.RollingUpdate": "One by one, without downtime", "form.strategy.Recreate": "Stop all, then start new",
    "form.nodeSelector": "Run only on computers with labels",
    "form.env": "Environment variables", "form.noEnv": "No variables.",
    "form.modeForm": "Simple form", "form.modeYaml": "YAML",
    "form.editTitle": "Edit {name}", "form.editSubtitle": "Saving creates a new version; instances are updated one by one.",
    "form.newTitle": "New app", "form.newSubtitle": "Tell flotilla what to run. You can change everything later.",
    "form.value": "value", "form.addEnv": "Add variable",
    "form.healthPath": "Page to check", "form.publishPort": "Publish on port",
    "form.publishPortHint": "Visitors open http://this-computer:PORT and flotilla shares them between instances. Leave empty to keep the app private.",
    "form.healthHint": "flotilla sends visitors only to healthy instances and restarts ones that stop responding.",
    "form.save": "Save", "form.create": "Create app", "form.saved": "Saved", "form.created": "{name} created. Starting instances…",
    "form.basics": "What to run", "form.name": "Name",
    "form.nameFixed": "The name cannot be changed.",
    "form.nameHint": "Lowercase letters, digits and dashes, e.g. my-website.",
    "form.commandHint": "The program and its arguments, exactly as you would type them in a terminal. Use $(PORT) where the program expects its port number.",
    "form.workingDirHint": "Folder the program runs in. Use a full path. Leave empty if the command uses full paths.",
    "form.replicas": "Number of instances", "form.replicasHint": "How many copies to run. More copies = more capacity and no downtime if one crashes.",
    "form.network": "Network",
    "form.listens": "The program listens on a network port",
    "form.listensHint": "flotilla picks a free port for every instance and passes it in the PORT environment variable.",
    "form.envHint": "Settings passed to the program, e.g. API keys or configuration.",
    "form.advanced": "Advanced settings",
    "form.cpu": "CPU to reserve", "form.cpuHint": "e.g. 500m = half a core. Used to decide where instances fit.",
    "form.memory": "Memory to reserve", "form.memoryHint": "e.g. 256Mi or 1Gi.",
    "form.strategyHint": "Use \"stop all\" for programs that must never run twice at the same time.",
    "form.nodeSelectorHint": "e.g. zone=a. Leave empty to run anywhere.",
    "form.changeNote": "What did you change?", "form.changeNotePlaceholder": "e.g. new design",
    "form.changeNoteHint": "Shown in the version history so you remember why you made this change.",
    "form.errName": "The name may only contain lowercase letters, digits and dashes.",
    "form.errExists": "An app called {name} already exists.",
    "form.errCommand": "Please enter the command to run.",
    "form.errHealthPort": "A health check needs a network port. Enable \"listens on a network port\".",
    "form.errPublishPort": "Publishing needs a network port. Enable \"listens on a network port\".",
    "form.errPort": "The port must be a number between 1 and 65535.",
    "form.errPortUsed": "Port {port} is already used by service {name}.",
    "form.errEnv": "\"{name}\" is not a valid variable name (letters, digits and _).",
    "form.defaultChangeNote": "created in the dashboard",
    "form.applied": "Applied",
    "form.result.created": "created", "form.result.configured": "updated", "form.result.unchanged": "unchanged", "form.result.failed": "failed",
    "form.apply": "Apply",
    "form.yamlComment": "# Describe your app here. Lines starting with # are comments.",
    "form.yamlHint": "For experienced users: describe apps and services in YAML (the same format as \"flotilla apply\"). Several objects can be separated with ---.",

    "nodes.none": "No computers are connected.",
    "nodes.podsCount": "{n} {n|instance|instances}",
    "nodes.cpuReserved": "CPU reserved", "nodes.memReserved": "Memory reserved",
    "nodes.heartbeat": "seen {age}",
    "nodes.subtitle": "Computers that run your apps. This computer is added automatically.",
    "nodes.add": "Add a computer",
    "nodes.aboutTitle": "Why several computers?",
    "nodes.aboutText": "If you connect more computers, flotilla spreads instances across them. When one computer goes offline, its instances are started on the others automatically.",
    "nodes.notFound": "This computer is not connected.",
    "nodes.resources": "Resources",
    "nodes.reservedHint": "Shows what apps reserved in their settings, not live usage.",
    "nodes.state": "State", "nodes.lastHeartbeat": "Last contact", "nodes.ip": "IP address", "nodes.system": "System",
    "nodes.agentVersion": "flotilla version", "nodes.labels": "Labels", "nodes.joined": "Connected since",
    "nodes.instances": "Instances on this computer ({n})", "nodes.noInstances": "Nothing runs here right now.",

    "services.subtitle": "A service gives an app one stable address and shares visitors between its instances.",
    "services.new": "New service", "services.empty": "No services yet. Publish an app on a port to create one.",
    "services.name": "Name", "services.address": "Address", "services.target": "App", "services.backends": "Ready instances",
    "services.notFound": "This service does not exist.",
    "services.detailSubtitle": "Visitors of this address are shared between the ready instances below.",
    "services.instancePort": "instance port", "services.instancePortField": "Instance port", "services.selector": "Selector",
    "services.backendsTitle": "Ready instances ({n})",
    "services.backendsHint": "Only instances that pass their health check receive visitors.",
    "services.noBackends": "No instance is ready, so visitors get no answer. Check the app's instances and events.",
    "services.chooseApp": "— choose an app —", "services.customSelector": "Custom selector (advanced)",
    "services.selectorHint": "Instances with these labels receive traffic, e.g. app=my-app.",
    "services.create": "Create service", "services.editTitle": "Edit service {name}", "services.newTitle": "New service",
    "services.formSubtitle": "Make an app reachable on a fixed port of this computer.",
    "services.errApp": "Please choose an app.",
    "services.port": "Port", "services.portHint": "The address will be http://this-computer:PORT.",
    "services.instancePortHint": "Name of the app's port (usually http).",
    "services.deleteTitle": "Delete service", "services.deleteConfirm": "Delete service {name}? The app keeps running but is no longer reachable on this port.",
    "services.deleted": "Service {name} deleted",

    "settings.language": "Language",
    "settings.connectTitle": "Connect another computer",
    "settings.tokenTitle": "Access token",
    "settings.tokenHint": "Other computers and command-line tools use this token to connect. Keep it secret, like a password.",
    "settings.showToken": "Show token",
    "settings.regenerate": "Generate new token",
    "settings.regenerateConfirm": "Computers connected with the old token will be disconnected until you restart them with the new one. Continue?",
    "settings.regenerated": "New token generated",
    "settings.remoteOff": "Right now flotilla only accepts connections from this computer. To let other computers join, restart it with:",
    "settings.remoteOffHint": "Then come back here for the exact command to run on the other computer.",
    "settings.connectStep1": "1. Download flotilla on the other computer (same version).",
    "settings.connectStep2": "2. Run this command there:",
    "settings.connectNeedToken": "Click \"Show token\" below to put your token into the command.",
    "settings.connectHint": "Both computers must be on the same network, and the firewall must allow port 7070.",
    "settings.changePassword": "Change password",
    "settings.passwordChanged": "Password changed",
    "settings.wrongCurrent": "The current password is wrong.",
    "settings.currentPassword": "Current password",
    "settings.forgotHint": "Forgot your password? Stop flotilla and run \"flotilla reset-password\".",
    "settings.about": "About",
    "settings.version": "Version", "settings.system": "System", "settings.dataDir": "Data folder", "settings.cli": "Command line",
    "settings.cliHint": "Everything in the dashboard can also be done from a terminal on this computer, e.g. \"flotilla get pods\". Run \"flotilla --help\" for all commands.",
  },

  uk: {
    "common.copied": "Скопійовано",
    "common.copyFailed": "Не вдалося скопіювати",
    "common.copy": "Копіювати",
    "common.close": "Закрити",
    "common.cancel": "Скасувати",
    "common.confirm": "Підтвердити",
    "common.live": "наживо",
    "common.reconnecting": "перепідключення…",
    "common.notFound": "Сторінку не знайдено",
    "common.serverUnreachable": "Немає зв'язку з flotilla. Вона ще працює?",
    "common.serverError": "Сервер відповів помилкою (код {code}).",
    "common.retryHint": "Запустіть flotilla — і сторінка відкриється сама.",
    "common.loading": "Завантаження…",
    "common.search": "Пошук…",
    "common.all": "Усі",
    "common.edit": "Редагувати",
    "common.delete": "Видалити",

    "time.now": "щойно", "time.s": "{n} с тому", "time.m": "{n} хв тому", "time.h": "{n} год тому", "time.d": "{n} {n|день|дні|днів} тому",
    "dur.s": "{n} с", "dur.m": "{n} хв", "dur.h": "{n} год", "dur.d": "{n} {n|день|дні|днів}",
    "unit.GB": "ГБ", "unit.MB": "МБ", "unit.KB": "КБ", "unit.B": "Б",

    "nav.overview": "Огляд", "nav.apps": "Застосунки", "nav.pods": "Екземпляри", "nav.services": "Сервіси",
    "nav.nodes": "Комп'ютери", "nav.events": "Події", "nav.settings": "Налаштування", "nav.logout": "Вийти",

    "auth.sessionExpired": "Сесія завершилась. Увійдіть знову.",
    "auth.create": "Створити пароль і продовжити",
    "auth.login": "Увійти",
    "auth.mismatch": "Паролі не збігаються.",
    "auth.tooShort": "Пароль має містити щонайменше {n} {n|символ|символи|символів}.",
    "auth.wrong": "Неправильний пароль.",
    "auth.tooMany": "Забагато спроб. Зачекайте трохи й спробуйте знову.",
    "auth.newPassword": "Новий пароль",
    "auth.password": "Пароль",
    "auth.repeat": "Повторіть пароль",
    "auth.welcome": "Ласкаво просимо до flotilla",
    "auth.signIn": "Вхід",
    "auth.setupHint": "Придумайте пароль до панелі. Він знадобиться щоразу, коли відкриваєте flotilla в новому браузері.",
    "auth.loginHint": "Введіть пароль до панелі.",
    "auth.setupLocalOnly": "Пароль ще не створено. З міркувань безпеки відкрийте цю сторінку на комп'ютері, де запущена flotilla.",
    "auth.forgot": "Забули? Виконайте «flotilla reset-password».",

    "status.app.healthy": "Працює", "status.app.updating": "Оновлюється", "status.app.degraded": "Працює не повністю", "status.app.stopped": "Зупинено",
    "status.pod.Running": "Працює", "status.pod.Starting": "Запускається", "status.pod.Pending": "Очікує",
    "status.pod.Unschedulable": "Немає місця", "status.pod.CrashLoopBackOff": "Постійно падає", "status.pod.Terminating": "Зупиняється",
    "status.pod.Succeeded": "Завершено", "status.pod.Failed": "Збій", "status.pod.StartError": "Не запускається",
    "status.node.Ready": "Онлайн", "status.node.NotReady": "Офлайн", "status.node.Cordoned": "Призупинено",

    "events.none": "Подій поки немає.", "events.when": "Коли", "events.type": "Тип", "events.reason": "Що",
    "events.object": "Об'єкт", "events.message": "Деталі", "events.warning": "Увага", "events.normal": "Інфо",
    "events.subtitle": "Усе, що відбувалося нещодавно: запуски, перезапуски, збої, оновлення.",
    "events.allTypes": "Усі типи", "events.onlyWarnings": "Лише попередження", "events.allObjects": "Усі об'єкти",

    "kind.Deployment": "Застосунок", "kind.Pod": "Екземпляр", "kind.Service": "Сервіс", "kind.Node": "Комп'ютер", "kind.ReplicaSet": "Версія",

    "logs.connecting": "підключення…", "logs.streaming": "наживо", "logs.ended": "потік завершено", "logs.lost": "зв'язок втрачено",
    "logs.follow": "Слідкувати", "logs.wrap": "Переносити рядки", "logs.download": "Завантажити", "logs.reload": "Оновити", "logs.title": "Логи: {name}",

    "overview.title": "Огляд",
    "overview.subtitle": "Стан ваших застосунків і комп'ютерів з першого погляду.",
    "overview.demoStarted": "Демо-застосунок запускається. Він буде доступний на порту {port}.",
    "overview.launchDemo": "Запустити демо-застосунок",
    "overview.welcomeTitle": "👋 Вітаємо! flotilla запускає ваші програми й доглядає за ними.",
    "overview.welcomeText": "Скажіть flotilla, яку програму запустити і скільки копій потрібно. Вона їх запустить, перезапустить після падіння, оновить без простою і розподілить відвідувачів між копіями.",
    "overview.step1": "Запустіть демо-застосунок, щоб побачити все в дії (кілька секунд).",
    "overview.step2": "Відкрийте його, потім спробуйте змінити кількість копій, перезапустити або оновити версію.",
    "overview.step3": "Коли будете готові, додайте свою програму: сайт, бота, API, скрипт…",
    "overview.createOwn": "Додати свій застосунок",
    "overview.appsHealthy": "застосунків працюють",
    "overview.podsReady": "екземплярів запущено",
    "overview.nodesReady": "комп'ютерів онлайн",
    "overview.services": "сервісів",
    "overview.nodeDown": "Комп'ютер {name} офлайн. Його застосунки переносяться на інші комп'ютери.",
    "overview.podProblem": "{name} ({app}): {status}",
    "overview.attention": "Потребує уваги",
    "overview.restarts": "{n} {n|перезапуск|перезапуски|перезапусків}",
    "overview.recentEvents": "Останні події",

    "apps.new": "Новий застосунок",
    "apps.subtitle": "Програми, які flotilla тримає запущеними. Кожен застосунок може мати кілька однакових екземплярів.",
    "apps.empty": "Застосунків поки немає.",
    "apps.name": "Назва", "apps.status": "Стан", "apps.instances": "Екземпляри", "apps.version": "Версія",
    "apps.address": "Адреса", "apps.updated": "Остання зміна", "apps.revisionN": "v{n}",
    "apps.notFound": "Такого застосунку немає (вже).",
    "apps.tabOverview": "Огляд", "apps.tabHistory": "Версії", "apps.tabEvents": "Події",
    "apps.open": "Відкрити", "apps.restart": "Перезапустити",
    "apps.instancesTitle": "Екземпляри", "apps.noInstances": "Жоден екземпляр не запущено. Збільште кількість екземплярів, щоб запустити.",
    "apps.settings": "Налаштування", "apps.created": "Створено",
    "apps.historyHint": "Кожна зміна застосунку створює нову версію. Якщо щось пішло не так — поверніться до попередньої одним кліком.",
    "apps.when": "Коли", "apps.changeNote": "Опис змін", "apps.current": "поточна", "apps.rollback": "Відкотити",
    "apps.yamlHint": "Повний опис застосунку у форматі YAML. Можна скопіювати, щоб зберегти або поділитися конфігурацією.",
    "apps.editYaml": "Редагувати як YAML",
    "apps.updating": "Оновлення до версії v{rev}: оновлено {updated} з {want} {want|екземпляра|екземплярів|екземплярів}, готових — {ready}. Старі екземпляри працюють, доки нові не будуть готові.",
    "apps.degraded": "Готово {ready} з {want} {want|екземпляра|екземплярів|екземплярів}. flotilla намагається це виправити — перевірте екземпляри нижче.",
    "apps.restartConfirm": "Перезапустити всі екземпляри {name}? Вони замінюються по одному, тож застосунок залишиться доступним.",
    "apps.restarting": "Перезапуск…",
    "apps.rollbackConfirm": "Відкотити {name} до версії v{rev}? Екземпляри замінюватимуться по одному.",
    "apps.rollingBack": "Відкат до v{rev}…",
    "apps.deleteTitle": "Видалити застосунок",
    "apps.deleteConfirm": "Видалити {name}? Усі його екземпляри буде зупинено. Це не можна скасувати.",
    "apps.deleteServices": "Також видалити його {n|сервіс|сервіси|сервіси} ({names})",
    "apps.deleted": "{name} видалено",

    "pods.name": "Назва", "pods.status": "Стан", "pods.restarts": "Перезапуски", "pods.node": "Комп'ютер",
    "pods.address": "Адреса", "pods.age": "Запущено", "pods.logs": "Логи", "pods.waiting": "очікує на комп'ютер",
    "pods.subtitle": "Кожна запущена копія кожного застосунку. Один екземпляр — це один процес на одному комп'ютері.",
    "pods.filterAll": "Усі", "pods.filterRunning": "Працюють", "pods.filterProblems": "З проблемами", "pods.filterPending": "Очікують",
    "pods.allNodes": "Усі комп'ютери", "pods.empty": "Жоден екземпляр не запущено.", "pods.app": "Застосунок",
    "pods.restart": "Перезапустити", "pods.gone": "Цього екземпляра вже немає. Можливо, застосунок замінив його новим.",
    "pods.pid": "ID процесу", "pods.started": "Процес запущено", "pods.lastExit": "Останній код виходу", "pods.created": "Створено",
    "pods.restartConfirm": "Перезапустити {name}? Його буде зупинено, а на його місце стане новий екземпляр.",
    "pods.restarting": "Перезапуск екземпляра…",

    "form.healthNone": "Без перевірки", "form.healthTcp": "Порт приймає з'єднання", "form.healthHttp": "Вебсторінка відповідає (HTTP)",
    "form.healthKeep": "Власна (залишити поточну)", "form.healthExec": "команда {cmd}",
    "form.command": "Команда", "form.workingDir": "Робоча тека", "form.ports": "Порти", "form.health": "Перевірка здоров'я",
    "form.restartPolicy": "Коли програма зупиняється",
    "form.restart.Always": "Завжди запускати знову", "form.restart.OnFailure": "Запускати знову лише після збою", "form.restart.Never": "Не запускати знову",
    "form.resources": "Зарезервовані ресурси",
    "form.strategy": "Як оновлювати",
    "form.strategy.RollingUpdate": "По одному, без простою", "form.strategy.Recreate": "Зупинити всі, потім запустити нові",
    "form.nodeSelector": "Запускати лише на комп'ютерах з мітками",
    "form.env": "Змінні середовища", "form.noEnv": "Змінних немає.",
    "form.modeForm": "Проста форма", "form.modeYaml": "YAML",
    "form.editTitle": "Редагування {name}", "form.editSubtitle": "Збереження створює нову версію; екземпляри оновлюються по одному.",
    "form.newTitle": "Новий застосунок", "form.newSubtitle": "Скажіть flotilla, що запускати. Усе можна змінити пізніше.",
    "form.value": "значення", "form.addEnv": "Додати змінну",
    "form.healthPath": "Сторінка для перевірки", "form.publishPort": "Опублікувати на порту",
    "form.publishPortHint": "Відвідувачі відкривають http://цей-комп'ютер:ПОРТ, а flotilla розподіляє їх між екземплярами. Залиште порожнім, щоб застосунок був недоступний ззовні.",
    "form.healthHint": "flotilla надсилає відвідувачів лише до здорових екземплярів і перезапускає ті, що перестали відповідати.",
    "form.save": "Зберегти", "form.create": "Створити застосунок", "form.saved": "Збережено", "form.created": "{name} створено. Запускаю екземпляри…",
    "form.basics": "Що запускати", "form.name": "Назва",
    "form.nameFixed": "Назву не можна змінити.",
    "form.nameHint": "Малі латинські літери, цифри й дефіси, напр. my-website.",
    "form.commandHint": "Програма та її аргументи — так, як ви ввели б їх у терміналі. Пишіть $(PORT) там, де програма очікує номер порту.",
    "form.workingDirHint": "Тека, у якій запускається програма. Вкажіть повний шлях. Залиште порожнім, якщо команда містить повні шляхи.",
    "form.replicas": "Кількість екземплярів", "form.replicasHint": "Скільки копій запускати. Більше копій — більше потужності і жодного простою, якщо одна впаде.",
    "form.network": "Мережа",
    "form.listens": "Програма слухає мережевий порт",
    "form.listensHint": "flotilla вибирає вільний порт для кожного екземпляра й передає його у змінній середовища PORT.",
    "form.envHint": "Налаштування, які передаються програмі, напр. ключі API чи конфігурація.",
    "form.advanced": "Додаткові налаштування",
    "form.cpu": "Резерв процесора", "form.cpuHint": "напр. 500m = половина ядра. Допомагає вирішити, де вмістяться екземпляри.",
    "form.memory": "Резерв пам'яті", "form.memoryHint": "напр. 256Mi або 1Gi.",
    "form.strategyHint": "«Зупинити всі» — для програм, які ніколи не можуть працювати у двох копіях одночасно.",
    "form.nodeSelectorHint": "напр. zone=a. Залиште порожнім, щоб запускати будь-де.",
    "form.changeNote": "Що ви змінили?", "form.changeNotePlaceholder": "напр. новий дизайн",
    "form.changeNoteHint": "Показується в історії версій, щоб ви пам'ятали, навіщо була ця зміна.",
    "form.errName": "Назва може містити лише малі латинські літери, цифри й дефіси.",
    "form.errExists": "Застосунок {name} вже існує.",
    "form.errCommand": "Введіть команду для запуску.",
    "form.errHealthPort": "Для перевірки здоров'я потрібен мережевий порт. Увімкніть «слухає мережевий порт».",
    "form.errPublishPort": "Для публікації потрібен мережевий порт. Увімкніть «слухає мережевий порт».",
    "form.errPort": "Порт має бути числом від 1 до 65535.",
    "form.errPortUsed": "Порт {port} вже зайнятий сервісом {name}.",
    "form.errEnv": "«{name}» — неправильна назва змінної (літери, цифри та _).",
    "form.defaultChangeNote": "створено в панелі",
    "form.applied": "Застосовано",
    "form.result.created": "створено", "form.result.configured": "оновлено", "form.result.unchanged": "без змін", "form.result.failed": "помилка",
    "form.apply": "Застосувати",
    "form.yamlComment": "# Опишіть тут свій застосунок. Рядки, що починаються з #, — коментарі.",
    "form.yamlHint": "Для досвідчених: опишіть застосунки й сервіси у YAML (той самий формат, що й «flotilla apply»). Кілька об'єктів розділяйте рядком ---.",

    "nodes.none": "Жоден комп'ютер не підключено.",
    "nodes.podsCount": "{n} {n|екземпляр|екземпляри|екземплярів}",
    "nodes.cpuReserved": "Зарезервовано процесора", "nodes.memReserved": "Зарезервовано пам'яті",
    "nodes.heartbeat": "на зв'язку {age}",
    "nodes.subtitle": "Комп'ютери, на яких працюють ваші застосунки. Цей комп'ютер додається автоматично.",
    "nodes.add": "Додати комп'ютер",
    "nodes.aboutTitle": "Навіщо кілька комп'ютерів?",
    "nodes.aboutText": "Якщо підключити більше комп'ютерів, flotilla розподілятиме екземпляри між ними. Коли один комп'ютер вимикається, його екземпляри автоматично запускаються на інших.",
    "nodes.notFound": "Цей комп'ютер не підключено.",
    "nodes.resources": "Ресурси",
    "nodes.reservedHint": "Показує, скільки зарезервували застосунки у своїх налаштуваннях, а не фактичне навантаження.",
    "nodes.state": "Стан", "nodes.lastHeartbeat": "Останній зв'язок", "nodes.ip": "IP-адреса", "nodes.system": "Система",
    "nodes.agentVersion": "Версія flotilla", "nodes.labels": "Мітки", "nodes.joined": "Підключено",
    "nodes.instances": "Екземпляри на цьому комп'ютері ({n})", "nodes.noInstances": "Зараз тут нічого не працює.",

    "services.subtitle": "Сервіс дає застосунку одну постійну адресу і розподіляє відвідувачів між його екземплярами.",
    "services.new": "Новий сервіс", "services.empty": "Сервісів поки немає. Опублікуйте застосунок на порту, щоб створити.",
    "services.name": "Назва", "services.address": "Адреса", "services.target": "Застосунок", "services.backends": "Готові екземпляри",
    "services.notFound": "Такого сервісу немає.",
    "services.detailSubtitle": "Відвідувачі цієї адреси розподіляються між готовими екземплярами нижче.",
    "services.instancePort": "порт екземпляра", "services.instancePortField": "Порт екземпляра", "services.selector": "Селектор",
    "services.backendsTitle": "Готові екземпляри ({n})",
    "services.backendsHint": "Відвідувачів отримують лише екземпляри, що пройшли перевірку здоров'я.",
    "services.noBackends": "Жоден екземпляр не готовий, тож відвідувачі не отримають відповіді. Перевірте екземпляри та події застосунку.",
    "services.chooseApp": "— оберіть застосунок —", "services.customSelector": "Власний селектор (для досвідчених)",
    "services.selectorHint": "Трафік отримують екземпляри з цими мітками, напр. app=my-app.",
    "services.create": "Створити сервіс", "services.editTitle": "Редагування сервісу {name}", "services.newTitle": "Новий сервіс",
    "services.formSubtitle": "Зробіть застосунок доступним на фіксованому порту цього комп'ютера.",
    "services.errApp": "Оберіть застосунок.",
    "services.port": "Порт", "services.portHint": "Адреса буде http://цей-комп'ютер:ПОРТ.",
    "services.instancePortHint": "Назва порту застосунку (зазвичай http).",
    "services.deleteTitle": "Видалити сервіс", "services.deleteConfirm": "Видалити сервіс {name}? Застосунок продовжить працювати, але не буде доступний на цьому порту.",
    "services.deleted": "Сервіс {name} видалено",

    "settings.language": "Мова",
    "settings.connectTitle": "Підключити інший комп'ютер",
    "settings.tokenTitle": "Токен доступу",
    "settings.tokenHint": "Інші комп'ютери та командний рядок використовують цей токен для підключення. Тримайте його в секреті, як пароль.",
    "settings.showToken": "Показати токен",
    "settings.regenerate": "Створити новий токен",
    "settings.regenerateConfirm": "Комп'ютери, підключені зі старим токеном, від'єднаються, доки ви не перезапустите їх з новим. Продовжити?",
    "settings.regenerated": "Новий токен створено",
    "settings.remoteOff": "Зараз flotilla приймає з'єднання лише з цього комп'ютера. Щоб інші комп'ютери могли підключитися, перезапустіть її так:",
    "settings.remoteOffHint": "Потім поверніться сюди — тут з'явиться точна команда для іншого комп'ютера.",
    "settings.connectStep1": "1. Завантажте flotilla на інший комп'ютер (тієї ж версії).",
    "settings.connectStep2": "2. Виконайте там цю команду:",
    "settings.connectNeedToken": "Натисніть «Показати токен» нижче, щоб підставити токен у команду.",
    "settings.connectHint": "Обидва комп'ютери мають бути в одній мережі, а брандмауер має дозволяти порт 7070.",
    "settings.changePassword": "Змінити пароль",
    "settings.passwordChanged": "Пароль змінено",
    "settings.wrongCurrent": "Поточний пароль неправильний.",
    "settings.currentPassword": "Поточний пароль",
    "settings.forgotHint": "Забули пароль? Зупиніть flotilla і виконайте «flotilla reset-password».",
    "settings.about": "Про програму",
    "settings.version": "Версія", "settings.system": "Система", "settings.dataDir": "Тека з даними", "settings.cli": "Командний рядок",
    "settings.cliHint": "Усе, що є в панелі, можна зробити й з терміналу на цьому комп'ютері, напр. «flotilla get pods». Виконайте «flotilla --help», щоб побачити всі команди.",
  },
};

Object.assign(dict.en, extra.en);
Object.assign(dict.uk, extra.uk);
Object.assign(dict.en, accessText.en);
Object.assign(dict.uk, accessText.uk);
Object.assign(dict.en, ui.en);
Object.assign(dict.uk, ui.uk);

let current = localStorage.getItem("flotilla.lang") || (navigator.language || "en").slice(0, 2);
if (!dict[current]) current = navigator.language?.startsWith("ru") ? "uk" : "en";

export const lang = () => current;

export function setLang(code) {
  if (!dict[code]) return;
  current = code;
  localStorage.setItem("flotilla.lang", code);
  document.documentElement.lang = code;
}

/**
 * t("apps.deleted", {name: "web"}); falls back to English, then to fallback, then to the key.
 * Words that depend on a number list their forms after it, see fill().
 */
export function t(key, vars, fallback) {
  const own = dict[current][key];
  return fill(own ?? dict.en[key] ?? fallback ?? key, vars, own === undefined ? "en" : current);
}

/**
 * fill("{n} {n|екземпляр|екземпляри|екземплярів}", {n: 5}, "uk") → "5 екземплярів"
 * fill("{n} {n|instance|instances}", {n: 5}, "en") → "5 instances"
 *
 * Ukrainian lists the forms for 1, 2 and 5 (and, if it differs from the one
 * for 2, a fourth for fractions: 1.5 екземпляра); English the ones for 1 and
 * for everything else. Names missing in vars are left as they are.
 */
export function fill(text, vars, code = current) {
  if (!vars) return text;
  return text.replace(/\{(\w+)(?:\|([^{}]*))?\}/g, (whole, name, forms) => {
    if (!Object.hasOwn(vars, name)) return whole;
    return forms === undefined ? String(vars[name]) : plural(vars[name], forms.split("|"), code);
  });
}

const pluralRules = { uk: new Intl.PluralRules("uk"), en: new Intl.PluralRules("en") };

function plural(value, forms, code) {
  const n = typeof value === "number" ? value : parseFloat(String(value).replace(",", "."));
  const rule = Number.isFinite(n) ? pluralRules[code].select(n) : "many"; // "?" or "…" instead of a number
  if (code === "en") return rule === "one" ? forms[0] : forms[forms.length - 1];
  return forms[{ one: 0, few: 1, many: 2, other: 3 }[rule]] ?? forms[1] ?? forms[0];
}

/** For dates and times: they follow the language of the dashboard, not the one of the browser. */
export function locale() {
  if (current === "uk") return "uk-UA";
  return navigator.language?.startsWith("en") ? navigator.language : "en-GB";
}

/** decimal("1.5") → "1,5" in Ukrainian. */
export const decimal = (number) => (current === "uk" ? String(number).replace(".", ",") : String(number));

const UNITS = [["d", 86400], ["h", 3600], ["m", 60], ["s", 1]];

/** fmtDuration(192) → "3 хв 12 с": the largest unit and, if it is not zero, the next one. */
export function fmtDuration(seconds) {
  const s = Math.max(0, Math.round(seconds));
  const i = UNITS.findIndex(([, size]) => s >= size);
  if (i < 0) return t("dur.s", { n: 0 });
  const [unit, size] = UNITS[i];
  const [nextUnit, nextSize] = UNITS[i + 1] || [];
  const rest = nextUnit ? Math.floor((s % size) / nextSize) : 0;
  return t(`dur.${unit}`, { n: Math.floor(s / size) }) + (rest ? " " + t(`dur.${nextUnit}`, { n: rest }) : "");
}

const GO_UNITS = { h: 3600, m: 60, s: 1, ms: 1e-3, us: 1e-6, "µs": 1e-6, ns: 1e-9 };

/** goDuration("1m30s") → "1 хв 30 с"; text that is not a Go duration stays as it is. */
export function goDuration(text) {
  if (!/^(?:\d+(?:\.\d+)?(?:h|ms|m|s|us|µs|ns))+$/.test(text)) return text;
  let seconds = 0;
  for (const [, n, unit] of text.matchAll(/([\d.]+)(h|ms|m|s|us|µs|ns)/g)) seconds += n * GO_UNITS[unit];
  return fmtDuration(seconds);
}

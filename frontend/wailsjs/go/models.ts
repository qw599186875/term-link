export namespace app {
	
	export class CryptoStatusResult {
	    hasMaster: boolean;
	    isUnlocked: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CryptoStatusResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasMaster = source["hasMaster"];
	        this.isUnlocked = source["isUnlocked"];
	    }
	}
	export class TransferDirRequest {
	    connId: string;
	    sessionId: string;
	    serverIp: string;
	    name: string;
	    localPath: string;
	    remotePath: string;
	
	    static createFrom(source: any = {}) {
	        return new TransferDirRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connId = source["connId"];
	        this.sessionId = source["sessionId"];
	        this.serverIp = source["serverIp"];
	        this.name = source["name"];
	        this.localPath = source["localPath"];
	        this.remotePath = source["remotePath"];
	    }
	}
	export class TransferRequest {
	    connId: string;
	    sessionId: string;
	    serverIp: string;
	    direction: string;
	    name: string;
	    localPath: string;
	    remotePath: string;
	    offset?: number;
	
	    static createFrom(source: any = {}) {
	        return new TransferRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connId = source["connId"];
	        this.sessionId = source["sessionId"];
	        this.serverIp = source["serverIp"];
	        this.direction = source["direction"];
	        this.name = source["name"];
	        this.localPath = source["localPath"];
	        this.remotePath = source["remotePath"];
	        this.offset = source["offset"];
	    }
	}

}

export namespace crypto {
	
	export class Manager {
	
	
	    static createFrom(source: any = {}) {
	        return new Manager(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace cygwinx {
	
	export class Info {
	    found: boolean;
	    root?: string;
	    bash?: string;
	    version?: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.root = source["root"];
	        this.bash = source["bash"];
	        this.version = source["version"];
	    }
	}

}

export namespace ftpx {
	
	export class ConnectRequest {
	    host: string;
	    port: number;
	    username: string;
	    password: string;
	    timeoutSecs: number;
	
	    static createFrom(source: any = {}) {
	        return new ConnectRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.timeoutSecs = source["timeoutSecs"];
	    }
	}

}

export namespace keysx {
	
	export class Manager {
	
	
	    static createFrom(source: any = {}) {
	        return new Manager(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace localterm {
	
	export class SpawnOption {
	    shell: string;
	    distro?: string;
	    cols?: number;
	    rows?: number;
	    cwd?: string;
	
	    static createFrom(source: any = {}) {
	        return new SpawnOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shell = source["shell"];
	        this.distro = source["distro"];
	        this.cols = source["cols"];
	        this.rows = source["rows"];
	        this.cwd = source["cwd"];
	    }
	}

}

export namespace model {
	
	export class TerminalCommandTip {
	    name: string;
	    usage: string;
	    desc: string;
	
	    static createFrom(source: any = {}) {
	        return new TerminalCommandTip(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.usage = source["usage"];
	        this.desc = source["desc"];
	    }
	}
	export class TerminalHighlightRule {
	    id: string;
	    pattern: string;
	    regex: boolean;
	    color: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TerminalHighlightRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.pattern = source["pattern"];
	        this.regex = source["regex"];
	        this.color = source["color"];
	        this.enabled = source["enabled"];
	    }
	}
	export class AppSettings {
	    theme: string;
	    skin?: string;
	    skinColor?: string;
	    fontSize: number;
	    language: string;
	    editorPath?: string;
	    sftpEditorAutoSave: boolean;
	    sftpEditorAutoSaveMs: number;
	    sftpEditorMaxBytes: number;
	    monitorInterval: number;
	    cpuAlertThreshold: number;
	    memoryAlertThreshold: number;
	    x11Enabled: boolean;
	    x11VcxsrvPath?: string;
	    masterPasswordEnabled: boolean;
	    rememberMasterPassword: boolean;
	    passwordPolicy?: string;
	    passwordSavePolicy: string;
	    proxyTimeout: number;
	    clientFingerprint: string;
	    customClientBanner: string;
	    keepAliveEnabled: boolean;
	    keepAliveSecs: number;
	    keepAliveMethod: string;
	    sshDefaultAuthMethod?: string;
	    sshPasswordCredentialId?: string;
	    sshPrivateKeyCredentialId?: string;
	    verifySshHostKey: boolean;
	    terminalTheme?: string;
	    terminalHighlightEnabled: boolean;
	    terminalHighlights?: TerminalHighlightRule[];
	    terminalCompletionEnabled: boolean;
	    terminalInlineSuggestion: boolean;
	    terminalCustomCommands?: TerminalCommandTip[];
	
	    static createFrom(source: any = {}) {
	        return new AppSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.skin = source["skin"];
	        this.skinColor = source["skinColor"];
	        this.fontSize = source["fontSize"];
	        this.language = source["language"];
	        this.editorPath = source["editorPath"];
	        this.sftpEditorAutoSave = source["sftpEditorAutoSave"];
	        this.sftpEditorAutoSaveMs = source["sftpEditorAutoSaveMs"];
	        this.sftpEditorMaxBytes = source["sftpEditorMaxBytes"];
	        this.monitorInterval = source["monitorInterval"];
	        this.cpuAlertThreshold = source["cpuAlertThreshold"];
	        this.memoryAlertThreshold = source["memoryAlertThreshold"];
	        this.x11Enabled = source["x11Enabled"];
	        this.x11VcxsrvPath = source["x11VcxsrvPath"];
	        this.masterPasswordEnabled = source["masterPasswordEnabled"];
	        this.rememberMasterPassword = source["rememberMasterPassword"];
	        this.passwordPolicy = source["passwordPolicy"];
	        this.passwordSavePolicy = source["passwordSavePolicy"];
	        this.proxyTimeout = source["proxyTimeout"];
	        this.clientFingerprint = source["clientFingerprint"];
	        this.customClientBanner = source["customClientBanner"];
	        this.keepAliveEnabled = source["keepAliveEnabled"];
	        this.keepAliveSecs = source["keepAliveSecs"];
	        this.keepAliveMethod = source["keepAliveMethod"];
	        this.sshDefaultAuthMethod = source["sshDefaultAuthMethod"];
	        this.sshPasswordCredentialId = source["sshPasswordCredentialId"];
	        this.sshPrivateKeyCredentialId = source["sshPrivateKeyCredentialId"];
	        this.verifySshHostKey = source["verifySshHostKey"];
	        this.terminalTheme = source["terminalTheme"];
	        this.terminalHighlightEnabled = source["terminalHighlightEnabled"];
	        this.terminalHighlights = this.convertValues(source["terminalHighlights"], TerminalHighlightRule);
	        this.terminalCompletionEnabled = source["terminalCompletionEnabled"];
	        this.terminalInlineSuggestion = source["terminalInlineSuggestion"];
	        this.terminalCustomCommands = this.convertValues(source["terminalCustomCommands"], TerminalCommandTip);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Command {
	    id: string;
	    name: string;
	    command: string;
	    note: string;
	    folderPath: string;
	    sortOrder: number;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Command(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.command = source["command"];
	        this.note = source["note"];
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class Credential {
	    id: string;
	    name: string;
	    type: string;
	    value: string;
	    passphrase?: string;
	    createdAt: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Credential(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.value = source["value"];
	        this.passphrase = source["passphrase"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	export class DiskInfo {
	    mount: string;
	    fsType: string;
	    totalGb: number;
	    usedGb: number;
	    percent: number;
	
	    static createFrom(source: any = {}) {
	        return new DiskInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mount = source["mount"];
	        this.fsType = source["fsType"];
	        this.totalGb = source["totalGb"];
	        this.usedGb = source["usedGb"];
	        this.percent = source["percent"];
	    }
	}
	export class DockerContainer {
	    id: string;
	    name: string;
	    image: string;
	    state: string;
	    status: string;
	    runningFor: string;
	    ports: string;
	
	    static createFrom(source: any = {}) {
	        return new DockerContainer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.image = source["image"];
	        this.state = source["state"];
	        this.status = source["status"];
	        this.runningFor = source["runningFor"];
	        this.ports = source["ports"];
	    }
	}
	export class DockerListResult {
	    available: boolean;
	    message?: string;
	    containers: DockerContainer[];
	
	    static createFrom(source: any = {}) {
	        return new DockerListResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.message = source["message"];
	        this.containers = this.convertValues(source["containers"], DockerContainer);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ElevateResult {
	    ok: boolean;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new ElevateResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.message = source["message"];
	    }
	}
	export class Favorite {
	    id: string;
	    type: string;
	    refId: string;
	    sortOrder: number;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Favorite(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.refId = source["refId"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class FileEntry {
	    name: string;
	    path: string;
	    isDir: boolean;
	    size: number;
	    modified: string;
	    permissions: string;
	    owner?: string;
	    group?: string;
	    uid?: number;
	    gid?: number;
	    isSymlink?: boolean;
	    linkTarget?: string;
	    linkIsDir?: boolean;
	    linkBroken?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FileEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.isDir = source["isDir"];
	        this.size = source["size"];
	        this.modified = source["modified"];
	        this.permissions = source["permissions"];
	        this.owner = source["owner"];
	        this.group = source["group"];
	        this.uid = source["uid"];
	        this.gid = source["gid"];
	        this.isSymlink = source["isSymlink"];
	        this.linkTarget = source["linkTarget"];
	        this.linkIsDir = source["linkIsDir"];
	        this.linkBroken = source["linkBroken"];
	    }
	}
	export class KeyDeployRequest {
	    keyId: string;
	    host: string;
	    port: number;
	    username: string;
	    password: string;
	    verifyHostKey?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new KeyDeployRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.keyId = source["keyId"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.verifyHostKey = source["verifyHostKey"];
	    }
	}
	export class KeyGenerateRequest {
	    name: string;
	    keyType: string;
	    bits: number;
	    comment: string;
	    passphrase?: string;
	
	    static createFrom(source: any = {}) {
	        return new KeyGenerateRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.keyType = source["keyType"];
	        this.bits = source["bits"];
	        this.comment = source["comment"];
	        this.passphrase = source["passphrase"];
	    }
	}
	export class KeyMeta {
	    id: string;
	    name: string;
	    keyType: string;
	    bits: number;
	    comment: string;
	    fingerprint: string;
	    publicKey: string;
	    filename: string;
	    createdAt: number;
	
	    static createFrom(source: any = {}) {
	        return new KeyMeta(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.keyType = source["keyType"];
	        this.bits = source["bits"];
	        this.comment = source["comment"];
	        this.fingerprint = source["fingerprint"];
	        this.publicKey = source["publicKey"];
	        this.filename = source["filename"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class LoginScriptRef {
	    id: string;
	    type: string;
	    refId?: string;
	    content?: string;
	
	    static createFrom(source: any = {}) {
	        return new LoginScriptRef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.refId = source["refId"];
	        this.content = source["content"];
	    }
	}
	export class MacroEvent {
	    keyChar: string;
	    delayMs: number;
	
	    static createFrom(source: any = {}) {
	        return new MacroEvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.keyChar = source["keyChar"];
	        this.delayMs = source["delayMs"];
	    }
	}
	export class MacroRecord {
	    id: string;
	    name: string;
	    note: string;
	    events: MacroEvent[];
	    folderPath: string;
	    sortOrder: number;
	    createdAt: string;
	    updatedAt: string;
	    replayDelayMode?: string;
	
	    static createFrom(source: any = {}) {
	        return new MacroRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.note = source["note"];
	        this.events = this.convertValues(source["events"], MacroEvent);
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.replayDelayMode = source["replayDelayMode"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ServiceInfo {
	    name: string;
	    loadState: string;
	    activeState: string;
	    subState: string;
	    description: string;
	    enabled: string;
	
	    static createFrom(source: any = {}) {
	        return new ServiceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.loadState = source["loadState"];
	        this.activeState = source["activeState"];
	        this.subState = source["subState"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	    }
	}
	export class ProcessInfo {
	    pid: number;
	    name: string;
	    user: string;
	    cpu: number;
	    mem: number;
	    rssKb: number;
	    state: string;
	    startTime: string;
	    elapsed: string;
	    command: string;
	
	    static createFrom(source: any = {}) {
	        return new ProcessInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pid = source["pid"];
	        this.name = source["name"];
	        this.user = source["user"];
	        this.cpu = source["cpu"];
	        this.mem = source["mem"];
	        this.rssKb = source["rssKb"];
	        this.state = source["state"];
	        this.startTime = source["startTime"];
	        this.elapsed = source["elapsed"];
	        this.command = source["command"];
	    }
	}
	export class MonitorSnapshot {
	    sessionId: string;
	    cpuPercent: number;
	    cpuCores: number[];
	    memTotalMb: number;
	    memUsedMb: number;
	    memPercent: number;
	    memAvailableMb: number;
	    memBuffersMb: number;
	    memCachedMb: number;
	    memSwapTotalMb: number;
	    memSwapUsedMb: number;
	    memSwapPercent: number;
	    netRxBytes: number;
	    netTxBytes: number;
	    netRxRate: number;
	    netTxRate: number;
	    netRxTotal: number;
	    netTxTotal: number;
	    diskTotalGb: number;
	    diskUsedGb: number;
	    diskPercent: number;
	    diskInodeUsed: number;
	    diskInodeTotal: number;
	    diskInodePercent: number;
	    disks: DiskInfo[];
	    uptimeSecs: number;
	    load1: number;
	    load5: number;
	    load15: number;
	    processes: ProcessInfo[];
	    services: ServiceInfo[];
	    timestamp: string;
	    unavailable?: string[];
	
	    static createFrom(source: any = {}) {
	        return new MonitorSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.cpuPercent = source["cpuPercent"];
	        this.cpuCores = source["cpuCores"];
	        this.memTotalMb = source["memTotalMb"];
	        this.memUsedMb = source["memUsedMb"];
	        this.memPercent = source["memPercent"];
	        this.memAvailableMb = source["memAvailableMb"];
	        this.memBuffersMb = source["memBuffersMb"];
	        this.memCachedMb = source["memCachedMb"];
	        this.memSwapTotalMb = source["memSwapTotalMb"];
	        this.memSwapUsedMb = source["memSwapUsedMb"];
	        this.memSwapPercent = source["memSwapPercent"];
	        this.netRxBytes = source["netRxBytes"];
	        this.netTxBytes = source["netTxBytes"];
	        this.netRxRate = source["netRxRate"];
	        this.netTxRate = source["netTxRate"];
	        this.netRxTotal = source["netRxTotal"];
	        this.netTxTotal = source["netTxTotal"];
	        this.diskTotalGb = source["diskTotalGb"];
	        this.diskUsedGb = source["diskUsedGb"];
	        this.diskPercent = source["diskPercent"];
	        this.diskInodeUsed = source["diskInodeUsed"];
	        this.diskInodeTotal = source["diskInodeTotal"];
	        this.diskInodePercent = source["diskInodePercent"];
	        this.disks = this.convertValues(source["disks"], DiskInfo);
	        this.uptimeSecs = source["uptimeSecs"];
	        this.load1 = source["load1"];
	        this.load5 = source["load5"];
	        this.load15 = source["load15"];
	        this.processes = this.convertValues(source["processes"], ProcessInfo);
	        this.services = this.convertValues(source["services"], ServiceInfo);
	        this.timestamp = source["timestamp"];
	        this.unavailable = source["unavailable"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class NoteRecord {
	    id: string;
	    title: string;
	    content: string;
	    contentType?: string;
	    folderPath: string;
	    sortOrder: number;
	    createdAt: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new NoteRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.content = source["content"];
	        this.contentType = source["contentType"];
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	
	export class ProxyRule {
	    id: string;
	    name: string;
	    application: string;
	    scope?: string;
	    targetHost: string;
	    targetPort: number;
	    action: string;
	    sortOrder: number;
	
	    static createFrom(source: any = {}) {
	        return new ProxyRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.application = source["application"];
	        this.scope = source["scope"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.action = source["action"];
	        this.sortOrder = source["sortOrder"];
	    }
	}
	export class QuickItem {
	    id: string;
	    type: string;
	    refId?: string;
	    name?: string;
	    content?: string;
	    note?: string;
	    folderPath: string;
	    sortOrder: number;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new QuickItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.refId = source["refId"];
	        this.name = source["name"];
	        this.content = source["content"];
	        this.note = source["note"];
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class ServerConfig {
	    id: string;
	    name: string;
	    serverType: string;
	    description?: string;
	    running: boolean;
	    port: number;
	    autoStopEnabled: boolean;
	    autoStopSeconds: number;
	    outputLog?: string;
	    tftpRoot?: string;
	    tftpBind?: string;
	    tftpShowDownloadOk: boolean;
	    tftpShowUploadOk: boolean;
	    tftpBufSize: number;
	    ftpRoot?: string;
	    ftpUsername?: string;
	    ftpPassword?: string;
	    ftpAllowAnonymous: boolean;
	    ftpUtf8: boolean;
	    ftpPromptBeforeConnect: boolean;
	    httpRoot?: string;
	    httpBind?: string;
	    httpDirectoryListing: boolean;
	    httpEnableTls: boolean;
	    httpBasicAuthEnabled: boolean;
	    httpBasicAuthUsername?: string;
	    httpBasicAuthPassword?: string;
	    sshAllowPassword: boolean;
	    sshAllowPubkey: boolean;
	    telnetMaxConn: number;
	    nfsSharedDir?: string;
	    nfsReadOnly: boolean;
	    vncPassword?: string;
	    vncReadOnly: boolean;
	    cronTasks?: string;
	    cygwinRoot?: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new ServerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.serverType = source["serverType"];
	        this.description = source["description"];
	        this.running = source["running"];
	        this.port = source["port"];
	        this.autoStopEnabled = source["autoStopEnabled"];
	        this.autoStopSeconds = source["autoStopSeconds"];
	        this.outputLog = source["outputLog"];
	        this.tftpRoot = source["tftpRoot"];
	        this.tftpBind = source["tftpBind"];
	        this.tftpShowDownloadOk = source["tftpShowDownloadOk"];
	        this.tftpShowUploadOk = source["tftpShowUploadOk"];
	        this.tftpBufSize = source["tftpBufSize"];
	        this.ftpRoot = source["ftpRoot"];
	        this.ftpUsername = source["ftpUsername"];
	        this.ftpPassword = source["ftpPassword"];
	        this.ftpAllowAnonymous = source["ftpAllowAnonymous"];
	        this.ftpUtf8 = source["ftpUtf8"];
	        this.ftpPromptBeforeConnect = source["ftpPromptBeforeConnect"];
	        this.httpRoot = source["httpRoot"];
	        this.httpBind = source["httpBind"];
	        this.httpDirectoryListing = source["httpDirectoryListing"];
	        this.httpEnableTls = source["httpEnableTls"];
	        this.httpBasicAuthEnabled = source["httpBasicAuthEnabled"];
	        this.httpBasicAuthUsername = source["httpBasicAuthUsername"];
	        this.httpBasicAuthPassword = source["httpBasicAuthPassword"];
	        this.sshAllowPassword = source["sshAllowPassword"];
	        this.sshAllowPubkey = source["sshAllowPubkey"];
	        this.telnetMaxConn = source["telnetMaxConn"];
	        this.nfsSharedDir = source["nfsSharedDir"];
	        this.nfsReadOnly = source["nfsReadOnly"];
	        this.vncPassword = source["vncPassword"];
	        this.vncReadOnly = source["vncReadOnly"];
	        this.cronTasks = source["cronTasks"];
	        this.cygwinRoot = source["cygwinRoot"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	
	export class SessionConfig {
	    id: string;
	    name: string;
	    protocol: string;
	    host: string;
	    port: number;
	    username: string;
	    authMethod: string;
	    password?: string;
	    privateKey?: string;
	    passphrase?: string;
	    parentFolderId?: string;
	    folderPath: string;
	    sortOrder: number;
	    tagColor?: string;
	    enableX11: boolean;
	    keepAliveInterval: number;
	    proxySessionId?: string;
	    extra?: Record<string, string>;
	    createdAt: string;
	    updatedAt: string;
	    keepAliveMode?: string;
	    keepAliveMethod?: string;
	    passwordCredentialId?: string;
	    privateKeyCredentialId?: string;
	    loginScripts?: LoginScriptRef[];
	    elevateEnabled?: boolean;
	    elevateMode?: string;
	    elevateUser?: string;
	    elevatePassword?: string;
	    elevatePasswordCredentialId?: string;
	    elevateTerminal?: boolean;
	    elevateMonitor?: boolean;
	    elevateSftp?: boolean;
	    quickFolders?: string[];
	    quickItems?: QuickItem[];
	    monitorPinnedProcesses?: string[];
	    monitorPinnedServices?: string[];
	    sftpInitialDir?: string;
	
	    static createFrom(source: any = {}) {
	        return new SessionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.protocol = source["protocol"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.authMethod = source["authMethod"];
	        this.password = source["password"];
	        this.privateKey = source["privateKey"];
	        this.passphrase = source["passphrase"];
	        this.parentFolderId = source["parentFolderId"];
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	        this.tagColor = source["tagColor"];
	        this.enableX11 = source["enableX11"];
	        this.keepAliveInterval = source["keepAliveInterval"];
	        this.proxySessionId = source["proxySessionId"];
	        this.extra = source["extra"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.keepAliveMode = source["keepAliveMode"];
	        this.keepAliveMethod = source["keepAliveMethod"];
	        this.passwordCredentialId = source["passwordCredentialId"];
	        this.privateKeyCredentialId = source["privateKeyCredentialId"];
	        this.loginScripts = this.convertValues(source["loginScripts"], LoginScriptRef);
	        this.elevateEnabled = source["elevateEnabled"];
	        this.elevateMode = source["elevateMode"];
	        this.elevateUser = source["elevateUser"];
	        this.elevatePassword = source["elevatePassword"];
	        this.elevatePasswordCredentialId = source["elevatePasswordCredentialId"];
	        this.elevateTerminal = source["elevateTerminal"];
	        this.elevateMonitor = source["elevateMonitor"];
	        this.elevateSftp = source["elevateSftp"];
	        this.quickFolders = source["quickFolders"];
	        this.quickItems = this.convertValues(source["quickItems"], QuickItem);
	        this.monitorPinnedProcesses = source["monitorPinnedProcesses"];
	        this.monitorPinnedServices = source["monitorPinnedServices"];
	        this.sftpInitialDir = source["sftpInitialDir"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SessionFolder {
	    id: string;
	    name: string;
	    parentFolderId?: string;
	    folderPath: string;
	    sortOrder: number;
	
	    static createFrom(source: any = {}) {
	        return new SessionFolder(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.parentFolderId = source["parentFolderId"];
	        this.folderPath = source["folderPath"];
	        this.sortOrder = source["sortOrder"];
	    }
	}
	export class SetDataDirResult {
	    ok: boolean;
	    migrated: number;
	    alreadyHasData: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SetDataDirResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.migrated = source["migrated"];
	        this.alreadyHasData = source["alreadyHasData"];
	    }
	}
	export class SftpEditSession {
	    id: string;
	    connId: string;
	    sessionId?: string;
	    remotePath: string;
	    localPath: string;
	    status: string;
	    error?: string;
	    remoteModified?: string;
	    size: number;
	    localModified?: string;
	    lastSync?: string;
	    bom?: boolean;
	    crlf?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SftpEditSession(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.connId = source["connId"];
	        this.sessionId = source["sessionId"];
	        this.remotePath = source["remotePath"];
	        this.localPath = source["localPath"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.remoteModified = source["remoteModified"];
	        this.size = source["size"];
	        this.localModified = source["localModified"];
	        this.lastSync = source["lastSync"];
	        this.bom = source["bom"];
	        this.crlf = source["crlf"];
	    }
	}
	export class SftpSaveRequest {
	    connId: string;
	    remotePath: string;
	    content: string;
	    expectedModified?: string;
	    expectedSize?: number;
	    bom?: boolean;
	    crlf?: boolean;
	    force?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SftpSaveRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connId = source["connId"];
	        this.remotePath = source["remotePath"];
	        this.content = source["content"];
	        this.expectedModified = source["expectedModified"];
	        this.expectedSize = source["expectedSize"];
	        this.bom = source["bom"];
	        this.crlf = source["crlf"];
	        this.force = source["force"];
	    }
	}
	export class SftpSaveResult {
	    ok: boolean;
	    conflict?: boolean;
	    modified?: string;
	    size: number;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new SftpSaveResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.conflict = source["conflict"];
	        this.modified = source["modified"];
	        this.size = source["size"];
	        this.message = source["message"];
	    }
	}
	export class SftpTextFile {
	    content: string;
	    size: number;
	    modified: string;
	    permissions: string;
	    bom: boolean;
	    crlf: boolean;
	    maxBytes: number;
	
	    static createFrom(source: any = {}) {
	        return new SftpTextFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.content = source["content"];
	        this.size = source["size"];
	        this.modified = source["modified"];
	        this.permissions = source["permissions"];
	        this.bom = source["bom"];
	        this.crlf = source["crlf"];
	        this.maxBytes = source["maxBytes"];
	    }
	}
	
	
	export class TestConnStep {
	    name: string;
	    ok: boolean;
	    detail?: string;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new TestConnStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.ok = source["ok"];
	        this.detail = source["detail"];
	        this.durationMs = source["durationMs"];
	    }
	}
	export class TestConnReport {
	    ok: boolean;
	    steps: TestConnStep[];
	    serverVersion?: string;
	    clientVersion?: string;
	    hostKeyType?: string;
	    hostKeyFingerprint?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestConnReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.steps = this.convertValues(source["steps"], TestConnStep);
	        this.serverVersion = source["serverVersion"];
	        this.clientVersion = source["clientVersion"];
	        this.hostKeyType = source["hostKeyType"];
	        this.hostKeyFingerprint = source["hostKeyFingerprint"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class TransferHistoryEntry {
	    id: string;
	    sessionId: string;
	    serverIp: string;
	    fileName: string;
	    remotePath: string;
	    localPath: string;
	    direction: string;
	    fileSize: number;
	    status: string;
	    error?: string;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new TransferHistoryEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sessionId = source["sessionId"];
	        this.serverIp = source["serverIp"];
	        this.fileName = source["fileName"];
	        this.remotePath = source["remotePath"];
	        this.localPath = source["localPath"];
	        this.direction = source["direction"];
	        this.fileSize = source["fileSize"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class TrashEntry {
	    id: string;
	    kind: string;
	    name: string;
	    origin: string;
	    deletedAt: string;
	    session?: SessionConfig;
	    command?: Command;
	    macro?: MacroRecord;
	    note?: NoteRecord;
	    folders?: SessionFolder[];
	    sessions?: SessionConfig[];
	    folderPaths?: string[];
	    commands?: Command[];
	    macros?: MacroRecord[];
	    notes?: NoteRecord[];
	
	    static createFrom(source: any = {}) {
	        return new TrashEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.origin = source["origin"];
	        this.deletedAt = source["deletedAt"];
	        this.session = this.convertValues(source["session"], SessionConfig);
	        this.command = this.convertValues(source["command"], Command);
	        this.macro = this.convertValues(source["macro"], MacroRecord);
	        this.note = this.convertValues(source["note"], NoteRecord);
	        this.folders = this.convertValues(source["folders"], SessionFolder);
	        this.sessions = this.convertValues(source["sessions"], SessionConfig);
	        this.folderPaths = source["folderPaths"];
	        this.commands = this.convertValues(source["commands"], Command);
	        this.macros = this.convertValues(source["macros"], MacroRecord);
	        this.notes = this.convertValues(source["notes"], NoteRecord);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TunnelConfig {
	    id: string;
	    name: string;
	    tunnelType: string;
	    sshSessionId: string;
	    localHost: string;
	    localPort: number;
	    remoteHost: string;
	    remotePort: number;
	    autoStart: boolean;
	    autoReconnect: boolean;
	    reconnectInterval: number;
	    active: boolean;
	    proxyRules: ProxyRule[];
	    proxyDefaultAction: string;
	    sortOrder: number;
	    createdAt: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.tunnelType = source["tunnelType"];
	        this.sshSessionId = source["sshSessionId"];
	        this.localHost = source["localHost"];
	        this.localPort = source["localPort"];
	        this.remoteHost = source["remoteHost"];
	        this.remotePort = source["remotePort"];
	        this.autoStart = source["autoStart"];
	        this.autoReconnect = source["autoReconnect"];
	        this.reconnectInterval = source["reconnectInterval"];
	        this.active = source["active"];
	        this.proxyRules = this.convertValues(source["proxyRules"], ProxyRule);
	        this.proxyDefaultAction = source["proxyDefaultAction"];
	        this.sortOrder = source["sortOrder"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TunnelRunState {
	    id: string;
	    running: boolean;
	    pid?: number;
	    localPort?: number;
	    error?: string;
	    startTime?: string;
	    needsRestart?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TunnelRunState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.running = source["running"];
	        this.pid = source["pid"];
	        this.localPort = source["localPort"];
	        this.error = source["error"];
	        this.startTime = source["startTime"];
	        this.needsRestart = source["needsRestart"];
	    }
	}

}

export namespace rdpx {
	
	export class Request {
	    host: string;
	    port: number;
	    username: string;
	    password: string;
	    fullscreen: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Request(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.fullscreen = source["fullscreen"];
	    }
	}

}

export namespace serialx {
	
	export class ListItem {
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new ListItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	    }
	}
	export class PortOption {
	    port: string;
	    baudRate: number;
	    dataBits: number;
	    parity: string;
	    stopBits: string;
	    flowControl: string;
	
	    static createFrom(source: any = {}) {
	        return new PortOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.baudRate = source["baudRate"];
	        this.dataBits = source["dataBits"];
	        this.parity = source["parity"];
	        this.stopBits = source["stopBits"];
	        this.flowControl = source["flowControl"];
	    }
	}

}

export namespace sshx {
	
	export class ConnManager {
	
	
	    static createFrom(source: any = {}) {
	        return new ConnManager(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}
	export class ConnectRequest {
	    host: string;
	    port: number;
	    username: string;
	    authMethod: string;
	    password?: string;
	    privateKey?: string;
	    passphrase?: string;
	    timeoutSecs: number;
	    keepAliveSecs: number;
	    keepAliveMethod?: string;
	    verifyHostKey?: boolean;
	    proxySessionId?: string;
	    clientVersion?: string;
	    elevateEnabled?: boolean;
	    elevateMode?: string;
	    elevateUser?: string;
	    elevatePassword?: string;
	    elevateTerminal?: boolean;
	    elevateMonitor?: boolean;
	    elevateSftp?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ConnectRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.authMethod = source["authMethod"];
	        this.password = source["password"];
	        this.privateKey = source["privateKey"];
	        this.passphrase = source["passphrase"];
	        this.timeoutSecs = source["timeoutSecs"];
	        this.keepAliveSecs = source["keepAliveSecs"];
	        this.keepAliveMethod = source["keepAliveMethod"];
	        this.verifyHostKey = source["verifyHostKey"];
	        this.proxySessionId = source["proxySessionId"];
	        this.clientVersion = source["clientVersion"];
	        this.elevateEnabled = source["elevateEnabled"];
	        this.elevateMode = source["elevateMode"];
	        this.elevateUser = source["elevateUser"];
	        this.elevatePassword = source["elevatePassword"];
	        this.elevateTerminal = source["elevateTerminal"];
	        this.elevateMonitor = source["elevateMonitor"];
	        this.elevateSftp = source["elevateSftp"];
	    }
	}
	export class HostKeyInfo {
	    host: string;
	    fingerprint: string;
	    keyType: string;
	    changed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new HostKeyInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.fingerprint = source["fingerprint"];
	        this.keyType = source["keyType"];
	        this.changed = source["changed"];
	    }
	}

}

export namespace store {
	
	export class Store {
	
	
	    static createFrom(source: any = {}) {
	        return new Store(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace transfer {
	
	export class Snapshot {
	    id: string;
	    name: string;
	    sessionId: string;
	    serverIp: string;
	    direction: string;
	    localPath: string;
	    remotePath: string;
	    totalBytes: number;
	    transferredBytes: number;
	    kind?: string;
	    itemsDone?: number;
	    itemsTotal?: number;
	    currentFile?: string;
	    status: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.sessionId = source["sessionId"];
	        this.serverIp = source["serverIp"];
	        this.direction = source["direction"];
	        this.localPath = source["localPath"];
	        this.remotePath = source["remotePath"];
	        this.totalBytes = source["totalBytes"];
	        this.transferredBytes = source["transferredBytes"];
	        this.kind = source["kind"];
	        this.itemsDone = source["itemsDone"];
	        this.itemsTotal = source["itemsTotal"];
	        this.currentFile = source["currentFile"];
	        this.status = source["status"];
	        this.error = source["error"];
	    }
	}

}


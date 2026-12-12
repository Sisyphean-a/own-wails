export namespace remotesend {
	
	export class Answer {
	    operationId: string;
	    challengeId: string;
	    decision: string;
	    secret: string;
	
	    static createFrom(source: any = {}) {
	        return new Answer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationId = source["operationId"];
	        this.challengeId = source["challengeId"];
	        this.decision = source["decision"];
	        this.secret = source["secret"];
	    }
	}
	export class BrowserReadInput {
	    operationId: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new BrowserReadInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationId = source["operationId"];
	        this.path = source["path"];
	    }
	}
	export class BrowserSelectionInput {
	    operationId: string;
	    paths: string[];
	
	    static createFrom(source: any = {}) {
	        return new BrowserSelectionInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationId = source["operationId"];
	        this.paths = source["paths"];
	    }
	}
	export class Directory {
	    id: string;
	    name: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new Directory(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	    }
	}
	export class Fault {
	    code: string;
	    message: string;
	    field?: string;
	    fileId?: string;
	    remotePath?: string;
	    details?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Fault(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.message = source["message"];
	        this.field = source["field"];
	        this.fileId = source["fileId"];
	        this.remotePath = source["remotePath"];
	        this.details = source["details"];
	    }
	}
	export class ReceiveInput {
	    operationId: string;
	    remotePath: string;
	
	    static createFrom(source: any = {}) {
	        return new ReceiveInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationId = source["operationId"];
	        this.remotePath = source["remotePath"];
	    }
	}
	export class Result {
	    ok: boolean;
	    data?: any;
	    error?: Fault;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.data = source["data"];
	        this.error = this.convertValues(source["error"], Fault);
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
	export class SecretChange {
	    operation: string;
	    value: string;
	
	    static createFrom(source: any = {}) {
	        return new SecretChange(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operation = source["operation"];
	        this.value = source["value"];
	    }
	}
	export class Server {
	    syncId?: string;
	    id: string;
	    name: string;
	    host: string;
	    port: number;
	    username: string;
	    authType: string;
	    privateKeyPath: string;
	    rememberSecret: boolean;
	    directories: Directory[];
	    defaultDirectoryId?: string;
	    hasSavedSecret?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Server(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.syncId = source["syncId"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.authType = source["authType"];
	        this.privateKeyPath = source["privateKeyPath"];
	        this.rememberSecret = source["rememberSecret"];
	        this.directories = this.convertValues(source["directories"], Directory);
	        this.defaultDirectoryId = source["defaultDirectoryId"];
	        this.hasSavedSecret = source["hasSavedSecret"];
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
	export class Settings {
	    schemaVersion: number;
	    servers: Server[];
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schemaVersion = source["schemaVersion"];
	        this.servers = this.convertValues(source["servers"], Server);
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
	export class SaveInput {
	    settings: Settings;
	    secrets: Record<string, SecretChange>;
	
	    static createFrom(source: any = {}) {
	        return new SaveInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], Settings);
	        this.secrets = this.convertValues(source["secrets"], SecretChange, true);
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
	
	export class SendTarget {
	    serverId: string;
	    remoteDirectory: string;
	
	    static createFrom(source: any = {}) {
	        return new SendTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serverId = source["serverId"];
	        this.remoteDirectory = source["remoteDirectory"];
	    }
	}
	
	
	export class StartInput {
	    followDirectoryLinks: boolean;
	    serverId: string;
	    remoteDirectory: string;
	    fileIds: string[];
	
	    static createFrom(source: any = {}) {
	        return new StartInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.followDirectoryLinks = source["followDirectoryLinks"];
	        this.serverId = source["serverId"];
	        this.remoteDirectory = source["remoteDirectory"];
	        this.fileIds = source["fileIds"];
	    }
	}
	export class TestInput {
	    server: Server;
	    secret?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server = this.convertValues(source["server"], Server);
	        this.secret = source["secret"];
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
	export class TrustUpdate {
	    serverId: string;
	    oldFingerprint: string;
	    newFingerprint: string;
	
	    static createFrom(source: any = {}) {
	        return new TrustUpdate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serverId = source["serverId"];
	        this.oldFingerprint = source["oldFingerprint"];
	        this.newFingerprint = source["newFingerprint"];
	    }
	}

}


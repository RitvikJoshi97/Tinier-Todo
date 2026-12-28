export namespace main {
	
	export class Column {
	    id: string;
	    name: string;
	    done?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Column(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.done = source["done"];
	    }
	}
	export class Board {
	    id: string;
	    name: string;
	    createdAt: string;
	    columns: Column[];
	    origin?: string;
	
	    static createFrom(source: any = {}) {
	        return new Board(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.createdAt = source["createdAt"];
	        this.columns = this.convertValues(source["columns"], Column);
	        this.origin = source["origin"];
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
	export class BoardsState {
	    boards: Board[];
	    activeBoardId: string;
	
	    static createFrom(source: any = {}) {
	        return new BoardsState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.boards = this.convertValues(source["boards"], Board);
	        this.activeBoardId = source["activeBoardId"];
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
	
	export class Comment {
	    id: number;
	    text: string;
	    timestamp: string;
	    editedAt?: string;
	    origin?: string;
	
	    static createFrom(source: any = {}) {
	        return new Comment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.text = source["text"];
	        this.timestamp = source["timestamp"];
	        this.editedAt = source["editedAt"];
	        this.origin = source["origin"];
	    }
	}
	export class CompanionDeviceInfo {
	    id: string;
	    name: string;
	    createdAt: string;
	    lastSeen: string;
	    lastAway: string;
	    expiresAt: string;
	
	    static createFrom(source: any = {}) {
	        return new CompanionDeviceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.createdAt = source["createdAt"];
	        this.lastSeen = source["lastSeen"];
	        this.lastAway = source["lastAway"];
	        this.expiresAt = source["expiresAt"];
	    }
	}
	export class CompanionPairing {
	    image: string;
	    link: string;
	    expiresAt: string;
	
	    static createFrom(source: any = {}) {
	        return new CompanionPairing(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.image = source["image"];
	        this.link = source["link"];
	        this.expiresAt = source["expiresAt"];
	    }
	}
	export class pairingRequest {
	    id: string;
	    deviceName: string;
	
	    static createFrom(source: any = {}) {
	        return new pairingRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.deviceName = source["deviceName"];
	    }
	}
	export class CompanionStatus {
	    enabled: boolean;
	    running: boolean;
	    port: number;
	    error: string;
	    devices: CompanionDeviceInfo[];
	    pending?: pairingRequest;
	    vpn: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CompanionStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.running = source["running"];
	        this.port = source["port"];
	        this.error = source["error"];
	        this.devices = this.convertValues(source["devices"], CompanionDeviceInfo);
	        this.pending = this.convertValues(source["pending"], pairingRequest);
	        this.vpn = source["vpn"];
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
	export class DiskEncryptionStatus {
	    state: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new DiskEncryptionStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.name = source["name"];
	    }
	}
	export class Draft {
	    fields: Record<string, string>;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Draft(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fields = source["fields"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	export class ReminderSettings {
	    enabled: boolean;
	    hour: number;
	
	    static createFrom(source: any = {}) {
	        return new ReminderSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.hour = source["hour"];
	    }
	}
	export class UpdateSettings {
	    enabled: boolean;
	    skippedVersion: string;
	    snoozedUntil: string;
	    lastChecked: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.skippedVersion = source["skippedVersion"];
	        this.snoozedUntil = source["snoozedUntil"];
	        this.lastChecked = source["lastChecked"];
	    }
	}
	export class Settings {
	    reminders: ReminderSettings;
	    updates: UpdateSettings;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reminders = this.convertValues(source["reminders"], ReminderSettings);
	        this.updates = this.convertValues(source["updates"], UpdateSettings);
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
	export class Ticket {
	    id: number;
	    name: string;
	    description: string;
	    project: string;
	    link: string;
	    deadline: string;
	    status: string;
	    comments: Comment[];
	    deletedAt?: string;
	    origin?: string;
	
	    static createFrom(source: any = {}) {
	        return new Ticket(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.project = source["project"];
	        this.link = source["link"];
	        this.deadline = source["deadline"];
	        this.status = source["status"];
	        this.comments = this.convertValues(source["comments"], Comment);
	        this.deletedAt = source["deletedAt"];
	        this.origin = source["origin"];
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
	export class TicketFields {
	    name: string;
	    description: string;
	    project: string;
	    link: string;
	    deadline: string;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new TicketFields(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.project = source["project"];
	        this.link = source["link"];
	        this.deadline = source["deadline"];
	        this.status = source["status"];
	    }
	}
	
	export class UpdateStatus {
	    current: string;
	    latest: string;
	    available: boolean;
	    show: boolean;
	    notes: string;
	    url: string;
	    publishedAt: string;
	    canInstall: boolean;
	    reason: string;
	    enabled: boolean;
	    devBuild: boolean;
	    lastChecked: string;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.latest = source["latest"];
	        this.available = source["available"];
	        this.show = source["show"];
	        this.notes = source["notes"];
	        this.url = source["url"];
	        this.publishedAt = source["publishedAt"];
	        this.canInstall = source["canInstall"];
	        this.reason = source["reason"];
	        this.enabled = source["enabled"];
	        this.devBuild = source["devBuild"];
	        this.lastChecked = source["lastChecked"];
	        this.error = source["error"];
	    }
	}

}


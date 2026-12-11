export namespace main {
	
	export class Script {
	    id: string;
	    name: string;
	    path: string;
	    args?: string;
	    is_active: boolean;
	    hot_reload?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Script(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.args = source["args"];
	        this.is_active = source["is_active"];
	        this.hot_reload = source["hot_reload"];
	    }
	}
	export class ScriptInput {
	    name: string;
	    path: string;
	    args: string;
	    is_active: boolean;
	    hot_reload: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ScriptInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.args = source["args"];
	        this.is_active = source["is_active"];
	        this.hot_reload = source["hot_reload"];
	    }
	}
	export class ScriptRunningStatus {
	    id: string;
	    running: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ScriptRunningStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.running = source["running"];
	    }
	}
	export class StartupStatus {
	    enabled: boolean;
	    app_path: string;
	    available: boolean;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new StartupStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.app_path = source["app_path"];
	        this.available = source["available"];
	        this.message = source["message"];
	    }
	}
	export class VersionInfo {
	    version: string;
	    commit: string;
	    build_date: string;
	
	    static createFrom(source: any = {}) {
	        return new VersionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.build_date = source["build_date"];
	    }
	}

}


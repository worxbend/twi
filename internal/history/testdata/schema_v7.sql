-- Frozen fixture: a history store at user_version 7, with a small data set.
-- Never edit; a new schema version gets a new fixture file.
--
-- The DDL is a fresh store's sqlite_master at T-016 (f36de8f), the last
-- schema 7 code; schema 7 added no objects over schema 6. The rows are the
-- schema 6 fixture's data set as the schema 7 upgrade persisted it:
-- redacted payloads, deleted flags and the boundary derived from the stored
-- user_messages_cleared control. The capture interval stays open, as a
-- crashed writer leaves it.
PRAGMA auto_vacuum=INCREMENTAL;
CREATE TABLE store_metadata(singleton INTEGER PRIMARY KEY CHECK(singleton=1),uuid TEXT NOT NULL,low_water INTEGER NOT NULL DEFAULT 0);
CREATE TABLE events(seq INTEGER PRIMARY KEY AUTOINCREMENT,channel TEXT NOT NULL,channel_id TEXT NOT NULL,kind TEXT NOT NULL,message_id TEXT NOT NULL,delivery_id TEXT NOT NULL,event_at INTEGER NOT NULL,received_at INTEGER NOT NULL,deleted INTEGER NOT NULL DEFAULT 0,payload BLOB NOT NULL);
CREATE UNIQUE INDEX event_message_identity ON events(channel,message_id,kind) WHERE message_id<>'';
CREATE UNIQUE INDEX event_delivery_identity ON events(channel,delivery_id,kind) WHERE delivery_id<>'';
CREATE INDEX event_channel_seq ON events(channel,seq);
CREATE INDEX event_channel_time ON events(channel,event_at,seq);
CREATE INDEX event_channel_received ON events(channel,received_at,seq);
CREATE TABLE capture_intervals(id INTEGER PRIMARY KEY,channel TEXT NOT NULL,session TEXT NOT NULL,transport TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER,heartbeat INTEGER NOT NULL,clean INTEGER NOT NULL DEFAULT 0);
CREATE INDEX capture_channel_time ON capture_intervals(channel,started);
CREATE TABLE capture_gaps(id INTEGER PRIMARY KEY,channel TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER NOT NULL,cause TEXT NOT NULL,lost INTEGER);
CREATE TABLE tombstones(channel TEXT NOT NULL,message_id TEXT NOT NULL,deleted_at INTEGER NOT NULL,PRIMARY KEY(channel,message_id));
CREATE TABLE moderation_boundaries(channel TEXT NOT NULL,user_id TEXT NOT NULL,user_login TEXT NOT NULL,before_at INTEGER NOT NULL,PRIMARY KEY(channel,user_id,user_login));
CREATE TABLE retention_state(channel TEXT PRIMARY KEY,event_at INTEGER NOT NULL,received_at INTEGER NOT NULL);
CREATE TABLE store_policy(singleton INTEGER PRIMARY KEY CHECK(singleton=1),retention_age INTEGER NOT NULL,max_bytes INTEGER NOT NULL);
CREATE VIRTUAL TABLE event_search USING fts5(text,channel UNINDEXED,tokenize='unicode61');
CREATE TRIGGER event_search_insert AFTER INSERT ON events WHEN NEW.kind='message' AND NEW.deleted=0 BEGIN INSERT INTO event_search(rowid,text,channel) VALUES(NEW.seq,json_extract(NEW.payload,'$.text'),NEW.channel); END;
CREATE TRIGGER event_search_delete AFTER DELETE ON events BEGIN DELETE FROM event_search WHERE rowid=OLD.seq; END;
CREATE TRIGGER event_search_update AFTER UPDATE OF payload,deleted ON events BEGIN DELETE FROM event_search WHERE rowid=OLD.seq; INSERT INTO event_search(rowid,text,channel) SELECT NEW.seq,json_extract(NEW.payload,'$.text'),NEW.channel WHERE NEW.kind='message' AND NEW.deleted=0; END;
INSERT INTO store_metadata(singleton,uuid) VALUES(1,'0123456789abcdef0123456789abcdef');
INSERT INTO store_policy VALUES(1,604800000000000,1073741824);
INSERT INTO events(seq,channel,channel_id,kind,message_id,delivery_id,event_at,received_at,deleted,payload) VALUES
(10,'alpha','1001','message','m1','',100,100,0,CAST('{"schema_version":1,"type":"message","id":"m1","channel":{"id":"1001","login":"alpha"},"author":{"id":"u1","login":"alice","display_name":"alice"},"text":"hello world","time_source":"event","transport":"irc","source":"history","cursor":null,"reply":null,"deleted":false}' AS BLOB)),
(11,'alpha','1001','message','m2','',200,200,1,CAST('{"schema_version":1,"type":"message","id":"m2","channel":{"id":"1001","login":"alpha"},"author":{"id":"u2","login":"bob","display_name":"bob"},"text":"","time_source":"event","transport":"irc","source":"history","cursor":null,"reply":null,"deleted":true,"fragments":null,"system_text":"","notice_parameters":null}' AS BLOB)),
(12,'alpha','1001','message','m3','',300,300,0,CAST('{"schema_version":1,"type":"message","id":"m3","channel":{"id":"1001","login":"alpha"},"author":{"id":"u3","login":"carol","display_name":"carol"},"text":"reply text","time_source":"event","transport":"irc","source":"history","cursor":null,"reply":{"parent_id":"m2","author_login":"bob","text":""},"deleted":false}' AS BLOB)),
(13,'alpha','1001','message','m4','',400,400,1,CAST('{"schema_version":1,"type":"message","id":"m4","channel":{"id":"1001","login":"alpha"},"author":{"id":"u4","login":"dave","display_name":"dave"},"text":"","time_source":"event","transport":"irc","source":"history","cursor":null,"reply":null,"deleted":true,"fragments":null,"system_text":"","notice_parameters":null}' AS BLOB)),
(15,'alpha','1001','user_messages_cleared','','',500,500,0,CAST('{"schema_version":1,"type":"user_messages_cleared","id":"","channel":{"id":"1001","login":"alpha"},"author":{"id":"","login":"","display_name":""},"text":"","time_source":"event","transport":"eventsub","source":"history","cursor":null,"reply":null,"deleted":false,"target_user_id":"u4"}' AS BLOB));
INSERT INTO moderation_boundaries VALUES('alpha','u4','',500);
INSERT INTO tombstones VALUES('alpha','m2',0);
INSERT INTO capture_intervals VALUES(1,'alpha','s1','irc',50,NULL,450,0);
INSERT INTO capture_gaps VALUES(1,'alpha',20,40,'startup',NULL);
PRAGMA user_version=7;

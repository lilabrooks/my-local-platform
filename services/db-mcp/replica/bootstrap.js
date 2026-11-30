const admin = db.getSiblingDB("admin");
const initiated = admin.runCommand({replSetInitiate: {
  _id: "freshness",
  members: [
    {_id: 0, host: "localhost:59195"},
    {_id: 1, host: "localhost:59196", priority: 0, votes: 0}
  ]
}});
if (initiated.ok !== 1) throw Error("replica set initiation failed");
const deadline = Date.now() + 60000;
while (!admin.hello().isWritablePrimary) {
  if (Date.now() >= deadline) throw Error("primary election timed out");
  sleep(100);
}

const readSecret = name => require("fs").readFileSync("/fixture/" + name, "utf8").trim();
admin.createUser({user: "replica_owner", pwd: readSecret("owner"), roles: ["root"]});
admin.auth("replica_owner", readSecret("owner"));
process.env.METER_READER = readSecret("reader");
load("/replica/seed.js");

// The view, roles and seed must have reached both members before the first MCP read.
const setup = db.getSiblingDB("meter_demo").runCommand({
  insert: "setup", documents: [{_id: "ready"}], writeConcern: {w: 2, j: true, wtimeout: 60000}
});
if (setup.ok !== 1 || setup.n !== 1 || setup.writeErrors || setup.writeConcernError)
  throw Error("setup was not acknowledged by both members");

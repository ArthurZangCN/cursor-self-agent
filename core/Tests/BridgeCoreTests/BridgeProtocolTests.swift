import XCTest
@testable import BridgeCore

final class BridgeProtocolTests: XCTestCase {
    func testStatusURLDropsTokenQuery() throws {
        let url = try XCTUnwrap(BridgeProtocol.statusURL("wss://relay.example/v1/ws?token=secret"))
        XCTAssertEqual(url.scheme, "https")
        XCTAssertEqual(url.path, "/v1/status")
        XCTAssertNil(url.query)
    }

    func testAppURLAndVersionOrder() throws {
        let url = try XCTUnwrap(BridgeProtocol.appURL("ws://relay.example:8787/v1/ws?role=phone"))
        XCTAssertEqual(url.scheme, "http")
        XCTAssertEqual(url.path, "/v1/app")
        XCTAssertNil(url.query)
        XCTAssertTrue(BridgeProtocol.versionLess("1.2.0", "1.3.0"))
        XCTAssertFalse(BridgeProtocol.versionLess("1.10.0", "1.2.0"))
        XCTAssertFalse(BridgeProtocol.versionLess("1.2.0", "1.2.0"))
    }

    func testURLAddsRoleAndUpgradesHTTPS() throws {
        let url = try XCTUnwrap(BridgeProtocol.websocketURL("https://relay.example/v1/ws"))
        XCTAssertEqual(url.scheme, "wss")
        XCTAssertTrue(url.query?.contains("role=phone") == true)
    }

    func testSessionsSortByLastUpdate() {
        let rows = [
            AgentSession(id: "a", workspaceId: "w", title: "old", status: "idle", updatedAt: 30),
            AgentSession(id: "b", workspaceId: "w", title: "live", status: "running", updatedAt: 10),
            AgentSession(id: "c", workspaceId: "w", title: "newer", status: "idle", updatedAt: 40),
            AgentSession(id: "d", workspaceId: "other", title: "x", status: "running", updatedAt: 99),
        ]
        let ordered = BridgeProtocol.sessions(in: "w", from: rows).map(\.id)
        XCTAssertEqual(ordered, ["c", "a", "b"])
    }

    func testSnapshotHistoryEventAndResult() throws {
        var state = BridgeState()
        try BridgeProtocol.apply(Data("""
        {"type":"snapshot","workspaces":[{"id":"w","path":"/work/app.code-workspace","name":"app","detail":"one · two","kind":"workspace"}],"sessions":[{"id":"s","workspaceId":"w","title":"t","status":"idle","updatedAt":1}],"models":[{"id":"m","name":"M"}],"usage":{"plan":"Pro","cursorModels":12.5,"otherModels":3}}
        """.utf8), to: &state)
        XCTAssertEqual(state.workspaces.map(\.id), ["w"])
        XCTAssertEqual(state.workspaces.first?.detail, "one · two")
        XCTAssertEqual(state.usage?.cursorModels, 12.5)
        XCTAssertEqual(state.usage?.otherModels, 3)
        XCTAssertEqual(state.sessions.first?.status, "idle")

        try BridgeProtocol.apply(Data("""
        {"type":"event","event":{"id":"e1","sessionId":"s","kind":"tool","text":"Read a","at":5}}
        """.utf8), to: &state)
        XCTAssertEqual(state.sessions.first?.status, "running")
        XCTAssertEqual(state.events["s"]?.count, 1)
        try BridgeProtocol.apply(Data("""
        {"type":"event","event":{"id":"e1","sessionId":"s","kind":"assistant","text":"正在查文件","at":6}}
        """.utf8), to: &state)
        XCTAssertEqual(state.events["s"]?.count, 1)
        XCTAssertEqual(state.events["s"]?.first?.text, "正在查文件")

        try BridgeProtocol.apply(Data("""
        {"type":"history","sessionId":"s","events":[{"id":"h","sessionId":"s","kind":"user","text":"hi","at":1}],"ready":true}
        """.utf8), to: &state)
        XCTAssertEqual(state.events["s"]?.map(\.kind), ["user"])
        try BridgeProtocol.apply(Data("""
        {"type":"event","event":{"id":"live","sessionId":"s","kind":"tool","text":"live","at":9}}
        """.utf8), to: &state)
        try BridgeProtocol.apply(Data("""
        {"type":"history","sessionId":"s","events":[{"id":"h","sessionId":"s","kind":"user","text":"hi","at":1},{"id":"a","sessionId":"s","kind":"assistant","text":"ok","at":2}],"ready":true,"hasMore":true}
        """.utf8), to: &state)
        XCTAssertEqual(state.events["s"]?.map(\.id), ["h", "a"])
        try BridgeProtocol.apply(Data("""
        {"type":"event","event":{"id":"local-1","sessionId":"s","kind":"user","text":"下一句","at":10}}
        """.utf8), to: &state)
        try BridgeProtocol.apply(Data("""
        {"type":"history","sessionId":"s","events":[{"id":"h","sessionId":"s","kind":"user","text":"hi","at":1},{"id":"a","sessionId":"s","kind":"assistant","text":"ok","at":2}],"ready":true,"hasMore":true}
        """.utf8), to: &state)
        XCTAssertEqual(state.events["s"]?.map(\.id), ["h", "a", "local-1"])
        XCTAssertTrue(state.moreHistory.contains("s"))
        XCTAssertTrue(state.loadedSessions.contains("s"))
        XCTAssertEqual(state.workspaces.first?.sessionCount, nil)

        var waiting = BridgeState()
        try BridgeProtocol.apply(Data("""
        {"type":"history","sessionId":"old","events":[],"ready":false,"hasMore":false}
        """.utf8), to: &waiting)
        XCTAssertFalse(waiting.loadedSessions.contains("old"))

        try BridgeProtocol.apply(Data("""
        {"type":"result","ok":false,"sessionId":"s","detail":"没有这个会话"}
        """.utf8), to: &state)
        XCTAssertEqual(state.lastResult, "没有这个会话")
        XCTAssertEqual(state.lastResultSession, "s")
    }

    func testCommandChoosesCreateOrAppend() throws {
        let created = BridgeProtocol.commandBody(workspaceID: "w", sessionID: nil, prompt: "hi", mode: "plan", model: "m", force: true, requestID: "r")
        let createdData = try JSONSerialization.data(withJSONObject: created)
        let createdJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: createdData) as? [String: Any])
        XCTAssertEqual(createdJSON["command"] as? String, "create")
        XCTAssertEqual(createdJSON["mode"] as? String, "plan")
        XCTAssertEqual(createdJSON["workspaceId"] as? String, "w")
        XCTAssertNil(createdJSON["sessionId"])

        let appended = BridgeProtocol.commandBody(workspaceID: "w", sessionID: "s", prompt: "more", mode: "ask", model: "", force: false, requestID: "r2")
        XCTAssertEqual(appended["command"] as? String, "append")
        XCTAssertEqual(appended["sessionId"] as? String, "s")
        XCTAssertNil(appended["workspaceId"])

        let attached = BridgeProtocol.commandBody(
            workspaceID: "w",
            sessionID: "s",
            prompt: "",
            mode: "agent",
            model: "",
            force: false,
            requestID: "r3",
            attachments: [PromptAttachment(name: "a.txt", mime: "text/plain", data: Data("hi".utf8))]
        )
        let files = try XCTUnwrap(attached["attachments"] as? [[String: String]])
        XCTAssertEqual(files.first?["name"], "a.txt")
        XCTAssertEqual(files.first?["data"], Data("hi".utf8).base64EncodedString())
    }
}

import CryptoKit
import Foundation

struct R2Error: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

/// Minimal S3 (SigV4) client for Cloudflare R2: PUT and DELETE of single objects.
struct R2Client {
    let settings: Settings

    private var host: String { "\(settings.accountID).r2.cloudflarestorage.com" }

    func put(file: URL, key: String, contentType: String) async throws {
        let data = try Data(contentsOf: file, options: .mappedIfSafe)
        let request = signedRequest(method: "PUT", key: key, payloadHash: Self.sha256Hex(data),
                                    extraHeaders: ["content-type": contentType])
        let (body, response) = try await URLSession.shared.upload(for: request, from: data)
        try Self.check(response, body: body)
    }

    func delete(key: String) async throws {
        let request = signedRequest(method: "DELETE", key: key, payloadHash: Self.sha256Hex(Data()))
        let (body, response) = try await URLSession.shared.data(for: request)
        try Self.check(response, body: body)
    }

    // MARK: - Signing

    private func signedRequest(method: String, key: String, payloadHash: String,
                               extraHeaders: [String: String] = [:]) -> URLRequest {
        let now = Date()
        let amzDate = Self.format(now, "yyyyMMdd'T'HHmmss'Z'")
        let dateStamp = Self.format(now, "yyyyMMdd")
        let path = "/" + ([settings.bucket] + key.split(separator: "/").map(String.init))
            .map(Self.uriEncode).joined(separator: "/")

        var headers = extraHeaders
        headers["host"] = host
        headers["x-amz-date"] = amzDate
        headers["x-amz-content-sha256"] = payloadHash

        let names = headers.keys.sorted()
        let canonicalHeaders = names.map { "\($0):\(headers[$0]!.trimmingCharacters(in: .whitespaces))\n" }.joined()
        let signedHeaders = names.joined(separator: ";")
        let canonicalRequest = [method, path, "", canonicalHeaders, signedHeaders, payloadHash].joined(separator: "\n")

        let scope = "\(dateStamp)/auto/s3/aws4_request"
        let stringToSign = ["AWS4-HMAC-SHA256", amzDate, scope,
                            Self.sha256Hex(Data(canonicalRequest.utf8))].joined(separator: "\n")

        var signingKey = SymmetricKey(data: Data("AWS4\(settings.secretAccessKey)".utf8))
        for part in [dateStamp, "auto", "s3", "aws4_request"] {
            signingKey = SymmetricKey(data: Data(HMAC<SHA256>.authenticationCode(for: Data(part.utf8), using: signingKey)))
        }
        let signature = HMAC<SHA256>.authenticationCode(for: Data(stringToSign.utf8), using: signingKey)
            .map { String(format: "%02x", $0) }.joined()

        var request = URLRequest(url: URL(string: "https://\(host)\(path)")!)
        request.httpMethod = method
        for (name, value) in headers where name != "host" {
            request.setValue(value, forHTTPHeaderField: name)
        }
        request.setValue("AWS4-HMAC-SHA256 Credential=\(settings.accessKeyID)/\(scope), "
                         + "SignedHeaders=\(signedHeaders), Signature=\(signature)",
                         forHTTPHeaderField: "Authorization")
        return request
    }

    private static func check(_ response: URLResponse, body: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw R2Error(message: "No response") }
        guard (200..<300).contains(http.statusCode) else {
            let text = String(data: body, encoding: .utf8) ?? ""
            let message = text.range(of: "(?<=<Message>).*?(?=</Message>)", options: .regularExpression)
                .map { String(text[$0]) } ?? HTTPURLResponse.localizedString(forStatusCode: http.statusCode)
            throw R2Error(message: "R2 \(http.statusCode): \(message)")
        }
    }

    private static func sha256Hex(_ data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }

    private static func uriEncode(_ segment: String) -> String {
        let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        return segment.addingPercentEncoding(withAllowedCharacters: allowed) ?? segment
    }

    private static func format(_ date: Date, _ pattern: String) -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(identifier: "UTC")
        formatter.dateFormat = pattern
        return formatter.string(from: date)
    }
}

# Kubernetes and a cloud SDK: a design sketch

Status: a sketch, being decided. It is written to find out what an SRE
or a platform engineer needs before deoxlang is a fit for the tools
they write: a Kubernetes client, and one cloud provider's request
signing with a few of its services, AWS first, what goes in std and
what does not, and how each is tested against local fakes rather than
a cluster or an account. The user was away when it was written; its
design questions were decided by the author and are listed in "Open
questions" for the user's review.

Issue: [#740](https://github.com/poolpOrg/deox/issues/740).

## Why

The persona page's sysadmin finds command literals, one static binary,
`deox audit`, and manifests in YAML read into structs. Then the tools
they write, an operator, a deploy step, a cleanup job, a cost report,
talk to a Kubernetes API server or to AWS, and deoxlang has neither:

- **Kubernetes**: an HTTP API with JSON bodies, but one whose
  authentication comes from a kubeconfig or a pod's mounted service
  account, whose objects have a shape per kind and version, and whose
  watch is a stream of events that ends, resumes from a
  resourceVersion, and sometimes says the version is too old to resume
  from. Every client gets the resumption wrong once.
- **AWS**: every request signed with Signature Version 4, a canonical
  form of the request hashed and signed with a key derived from the
  secret, the date, the region and the service; credentials found by
  a chain (the environment, the shared files, the instance's metadata,
  a web identity token in EKS); and services that speak JSON, a query
  string with XML answers, or REST with XML (S3).

## What there is

- `net/https`: a client over HTTP/1.1 and HTTP/2, `send` for a whole
  response and `open` for a body read as it arrives, which is what a
  watch is; TLS through `crypto/tls`, with roots and a client
  certificate, but each from a file.
- `encoding/json` and `encoding/yaml` into and out of structs,
  `encoding/base64`, `encoding/pem`.
- `crypto/sha256`, `crypto/hmac`, `crypto/x509`.
- `os/process`, to run a kubeconfig's exec plugin; `time`, tasks and
  task scopes.
- Not there: an XML decoder, which S3's and STS's answers need; TLS
  roots, certificates and keys given as bytes, which a kubeconfig's
  `certificate-authority-data` and `client-key-data` are.

## How others do it

- **client-go** (Go): typed clients generated from the API's Go types,
  a dynamic client for any kind, `rest.InClusterConfig` and
  `clientcmd` for the two sources of configuration, and above the
  watch the informer: a list, then a watch from its resourceVersion, a
  cache, and a relist when the watch says 410 Gone. kube-rs (Rust) has
  the same layers, with the types generated from the OpenAPI document.
- **The AWS SDKs**: each service's client generated from its Smithy
  model; a signer shared by all; a credential provider chain; retries
  with backoff and a token bucket. The signer is the part every
  community SDK writes by hand first; aws4 (Node) and aws-sigv4 (Rust)
  are a few hundred lines.

## Decision: what goes where

- **Modules of their own, not std**: `deox-kube` and `deox-aws`, as
  the gRPC stack (docs/grpc.md) and the PostgreSQL driver are. Both
  follow APIs that change with Kubernetes releases and AWS's services,
  not with the toolchain, and a program pins the version it was
  tested with. The repositories do not exist yet; making them is the
  user's (open questions).
- **What is general goes in std**, each a step of this sketch:
  - TLS roots, a certificate and a key given as PEM text, beside the
    files `crypto/tls` takes today, the key held as a
    `Secret[string]` (docs/secrets.md);
  - `encoding/xml`, a decoder into structs and a `Value` tree, as
    `encoding/json` and `encoding/yaml` have, without DTDs or entity
    expansion, which an API's answers do not use and an attacker's do.

## The design

### Kubernetes

- **Configuration.** `kube.in_cluster()` reads the pod's service
  account (the token, `ca.crt` and the namespace under
  /var/run/secrets/kubernetes.io/serviceaccount, the host and port
  from `KUBERNETES_SERVICE_HOST` and `_PORT`), and reads the token
  again when it changes, since the kubelet rotates it.
  `kube.from_kubeconfig(path, context)` reads a kubeconfig, or
  `$KUBECONFIG`'s list of files merged as kubectl merges them when the
  path is "", and takes a context's cluster and user: a server and its CA, by
  file or inline data; a client certificate and key, by file or data;
  a bearer token or token file; or an exec plugin (`aws eks
  get-token`, `gke-gcloud-auth-plugin`), run through `os/process`, its
  ExecCredential read as JSON and kept until its expiry.
  `kube.config()` tries the first, then the second, as client-go's
  default does.
- **Resources.** A kind is a struct with its `apiVersion`, `kind`,
  `metadata` (`kube.ObjectMeta`), `spec` and `status`, decoded by
  `encoding/json`. The package carries hand-written types for the
  kinds a tool uses most: Namespace, Pod, Service, ConfigMap, Secret
  (whose data is `Secret[string]`), Node, Event, Deployment,
  StatefulSet, DaemonSet, Job, CronJob. Any other kind, a custom
  resource among them, is `kube.Object`, a `json.Value` with its
  metadata typed, or a struct the program declares with the same
  shape. A struct says its group, version and plural with an
  attribute, `@resource("apps", "v1", "deployments")`.
- **The client.** `kube.Api[T]` for one kind in one namespace or in
  all: `get`, `list` with label and field selectors and continuation
  tokens, `create`, `replace` (with the resourceVersion it read, so a
  conflict is a 409 the caller sees), `patch` (JSON merge patch and
  server-side apply, with a field manager), `delete` with
  propagation, and the `status` and `scale` subresources. Errors are
  `kube.Error`, the API's Status: its code, reason and message.
- **Watch.** `api.watch(from)` opens a watch through `https.Client.open`
  and yields `Added`, `Modified`, `Deleted` and `Bookmark` events with
  the object decoded. `kube.Watcher[T]` is the loop every client needs
  above it: a list, a watch from the list's resourceVersion with
  bookmarks asked for, a new watch from the last version seen when one
  ends, and a new list when the server answers 410 Gone, giving the
  caller the objects that changed while it was away. A cache of the
  objects by key, an informer, is the caller's map, filled from those
  events; a work queue and leader election are left for later.
- **HTTP/2** to the API server, through `net/https`'s client, which
  speaks it over TLS by ALPN; JSON, not protobuf, for every kind.

### AWS

- **Signing.** `aws.sign(req, creds, region, service, now)` adds the
  `Authorization`, `X-Amz-Date`, `X-Amz-Content-Sha256` and, with a
  session token, `X-Amz-Security-Token` headers, as SigV4 defines them:
  the canonical request (method, the path's segments each encoded
  once, or twice for every service but S3, the query sorted, the
  signed headers lower-cased and trimmed, the payload's SHA-256 or
  `UNSIGNED-PAYLOAD`), the string to sign, and the key from HMAC-SHA256
  over the date, the region, the service and "aws4_request".
  `aws.presign` puts the same in the query, for a URL that expires.
  The secret key is a `Secret[string]`; the signature comes from
  `crypto/hmac`, which treats it as one.
- **Credentials.** `aws.credentials()` is the default chain: the
  environment (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`,
  `AWS_SESSION_TOKEN`); the shared files, `~/.aws/credentials` and
  `~/.aws/config` with `AWS_PROFILE`, read by a small INI reader of
  the module's; a web identity token (`AWS_WEB_IDENTITY_TOKEN_FILE` and
  `AWS_ROLE_ARN`, which EKS sets), exchanged with STS; the ECS
  container endpoint; and EC2's instance metadata with an IMDSv2
  token. Temporary credentials are refreshed before they expire, by
  one task, whichever caller asks first.
- **Services.** Three, one of each protocol:
  - **S3**, REST and XML: `get_object` (its body read as it arrives,
    a range), `put_object` (a string, or a body streamed with
    `UNSIGNED-PAYLOAD` over TLS), `head_object`, `delete_object`,
    `list_objects_v2` with its continuation, the multipart upload of a
    large object, and presigned URLs; virtual-hosted addresses, and
    path-style for an endpoint that needs it, as a fake does.
  - **STS**, a query and XML: `get_caller_identity`, `assume_role`,
    `assume_role_with_web_identity`, which the credential chain uses.
  - **DynamoDB**, JSON: `get_item`, `put_item`, `delete_item`,
    `update_item`, `query` and `scan` with their pagination, items as
    `aws.Attr`, DynamoDB's typed value, or a struct through
    `encoding/json`-like derivation.
  Each is written by hand from the service's documented API, not
  generated: a generator from AWS's Smithy models is a download and a
  step of its own (open questions).
- **Retries**: the standard mode's, three attempts with jittered
  backoff for throttling, 5xx and connection errors, and a request
  that is not idempotent retried only when it never reached the
  server.
- **Endpoints**: from the region and the service, with
  `AWS_ENDPOINT_URL` and a per-client override for a fake.

## Errors

A Kubernetes call that the server refuses is `kube.Error` with the
API's Status; a watch that ends is not an error, and one the server
refuses as too old is the relist `Watcher` does. An AWS call's error is
`aws.Error` with the service's code (`NoSuchKey`, `ThrottlingException`,
`ConditionalCheckFailedException`), its message and request ID, after
the retries. A missing credential names each source the chain tried.

## Capabilities

The modules use `net` for their calls, `fs` to read a kubeconfig, a
service account's files and the shared AWS files, `env` for the
variables, `process` for an exec plugin, and `random` for retries'
jitter. A tool that only lists pods uses `net`, `fs` and `env`, which
`deox audit` shows. No syntax and no checker change; `@resource` is an
attribute that compile-time reflection reads.

## Alternatives not taken

- **Generated types and clients.** Kubernetes's OpenAPI document and
  AWS's Smithy models describe everything, and a generator would cover
  every kind and service. Each is a download and a generator to write
  and keep; the hand-written subset is what the persona's tools use,
  and the dynamic `kube.Object` reaches the rest of Kubernetes.
- **Binding the Go SDKs or the AWS C runtime.** client-go cannot be
  bound; the AWS Common Runtime (aws-c-auth) can, but brings its own
  event loop and HTTP client beside std's, and its signer is the
  smallest part of it.
- **Protobuf to the API server.** Faster for large lists, but only for
  built-in kinds, and JSON is what every fake and every custom resource
  speaks.
- **An informer with a work queue and leader election in the first
  steps.** They are what an operator needs, after the watch is right;
  they come later, each a step.

## How it would be built

Each step stands alone, with its own test. Steps 1 and 2 are in std;
the rest in the modules.

1. **PEM in memory for TLS.** `tls.Config` gains `roots_pem`,
   `cert_pem` and `key_pem`, the key a `Secret[string]`, used when the
   file fields are "". Test: a server and a client over the loopback
   configured from strings, a client certificate checked by the
   server; a bad PEM refused at the Config's use; the key's buffer
   wiped when the Config is dropped (docs/secrets.md's test).
2. **`encoding/xml`.** A decoder into structs, by element and attribute
   names given with `@xml`, and a `Value` tree; escapes, CDATA and
   namespaces; no DTD, no entities beyond the five predefined, a
   depth and size limit. Test: S3's and STS's documented answers;
   each refusal (a DTD, an unknown entity, a document past the depth
   limit); a fuzz test that the decoder never panics.
3. **SigV4 and the credential chain.** Test: the signatures of
   requests built in the test, checked by an independent signer
   written with Python's standard `hmac` and `hashlib` in testdata,
   and, if its download is approved, AWS's SigV4 test suite; each
   credential source in turn, the environment, files written by the
   test, and fake ECS, IMDSv2 and STS endpoints served by the test.
4. **S3, STS and DynamoDB.** Test: each call against a fake of the
   service written in deoxlang in the module's tests, which checks
   every request's signature with step 3's signer and answers as the
   documentation says; a large object uploaded in parts and read back
   as it streams; DynamoDB's pagination; retries after a throttle. If
   the download of moto (a Python fake of AWS) is approved, the same
   tests against it as well.
5. **Kubernetes configuration and the client.** In-cluster and
   kubeconfig, every kind of user, and `Api[T]`'s calls. Test: a fake
   API server in the module's tests, serving typed and custom
   resources from a map with resourceVersions, over TLS with a CA and
   a client certificate made by the test; a kubeconfig with inline
   data, a token file, and an exec plugin that is a deoxlang program
   built by the test; a conflict on replace; server-side apply's
   answer. If the download of kind or envtest's apiserver is
   approved, the same tests against a real API server.
6. **Watch.** `watch` and `Watcher[T]`. Test: against the fake, a
   watch that the server ends and that resumes from the last version
   with no event lost or repeated; bookmarks; a 410 Gone answered by a
   relist that reports what changed; under the simulator, a
   connection cut at random under a hundred seeds, the watcher's view
   of the objects equal to the server's at the end. This step also
   updates the persona page's "not yet" line for the sysadmin.

## Open questions

The user was away when this was written. Each question below was
decided by the author, as the text above says, and is listed for the
user's review; the steps change if an answer differs.

- **Where it lives.** Decided: modules of their own, `deox-kube` and
  `deox-aws`, with std gaining PEM in memory for TLS and
  `encoding/xml`. The alternative is std, as `std/cloud/kube` and
  `std/cloud/aws`, which would let steps 3 to 6 start without new
  repositories; making them is the user's.
- **Which provider.** Decided: AWS, as the issue says first. GCP's and
  Azure's signing (OAuth2 tokens from a service account, and Azure's
  shared key and Entra tokens) would be modules of their own, later.
- **Which AWS services.** Decided: S3, STS and DynamoDB, one per
  protocol. SQS, Secrets Manager and EC2 are the next candidates.
- **Hand-written, not generated.** Decided for both, with the
  generators as later steps once their downloads are approved.
- **The informer.** Decided: the `Watcher` and a cache the caller
  keeps; the work queue and leader election later.
- **Downloads, awaiting the user.** AWS's SigV4 test suite; moto for
  step 4; kind or envtest's kube-apiserver and etcd for step 5; the
  OpenAPI document and Smithy models for a later generator. Without
  them, steps 3 to 6 test against fakes written in deoxlang and a
  signer written with Python's standard library.

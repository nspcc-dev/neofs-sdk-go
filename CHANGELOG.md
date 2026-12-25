# Changelog

## [Unreleased]

New features:

Behaviour changes:
 * Simple API v2.29+ requests are no longer signed (#930)

Improvements:
 * Vectored writes of object payload to plain TCP connections (#950)

Bugs fixed:
 * Context errors of unary client RPCs not matching context.Canceled/DeadlineExceeded (#923)
 * Double brackets in IPv6 endpoint addresses with no explicit port (#922)
 * Pool health check returning nodes under maintenance to rotation (#945)
 * Pool returning ErrUnhealthy while there is a healthy node of the same priority (#944)
 * Pool read operations failing instead of switching to another node when the selected one is unavailable (#915)
 * `PayloadReader` providing more bytes than the payload length (#955)
 * Pool counting operations canceled by the caller as node errors (#955)

## [1.0.0-rc.25] - 2026-12-03

New features:
 * Minimum EC parts in policies (#903)
 * Support for policies with limited number of nodes (#907)
 * New container attribute management API (#905)
 * PUT streams are a strict sequence of messages with unique IDs now (#909, #849)
 * NeoFS API v2.29 request signature scheme (#918)
 * "Select all" semantics in placement rules (#920)

Behaviour changes:
 * Simpler EACL	header value lookup API supporting lazy fetching (#913)
 * Empty data chunk are rejected in GET payload stream now (#904)
 * REP 0 placement rules are rejected as invalid now (#920)
 * Request X-headers are no longer supported (#928)

Improvements:
 * Payload size can be automatically obtained from seekable readers in slicer (#900)
 * Documentation cross-references are links now (#926)

Bugs fixed:
 * Context errors returned from client not matching context.Canceled/DeadlineExceeded (#902)
 * Matching unavailable object attributes in EACL for SEARCH and DELETE (#908)
 * Hardened session token delegation chain check (#914)
 * Missing errors of some failed calls in client operation statistics (#911)
 * Connection leaks on client dial failure and pool node recovery (#916)
 * `PlacementPolicy.DecodeString` validating previous receiver value instead of parsed policy and incomplete filter/selector validation in `PlacementPolicy.Verify` (#927)

## [1.0.0-rc.24] - 2026-10-27

New features:
 * Expration time header field support (#885, #889, #895)
 * Valid until meta header field support (#886)

Behaviour changes:
 * Removed deprecated ObjectSearchInit client API (#880)
 * Removed object/relations package (#880)
 * Removed deprecated ObjectRangeInit client API (#880)
 * Removed no-op deprecated PrmObjectPutInit.SetCopiesNumber method (#880)
 * Removed deprecated SyncContainerWithNetwork client function and associated container methods (#880)
 * API version 2.28 is used by default now (#886)
 * New methods for EC part selection in client Get (#887)
 * X-Headers are deprecated and will be removed in future releases (#887)

Improvements:
 * Access method for protobuf buffer list (#881)
 * EC rule limit constants are exported now (#890, #891)
 * OID placement function is detached from network map now (#888)
 * Missing response body is a separate client error now (#894)
 * user.DecodeBytes function (#897)
 * Container requests signed with explicit signer now (#898)

Bugs fixed:
 * Incorrect verification for EC parts in client Get (#890)
 * Zero capacity and/or price leading to zero weights during object placement calculations (#888)
 * Stale state not reset in some CopyTo/Unmarshal methods (#896)
 * Incorrect handling of premature OK response from server on object Put (#883)
 * Incorrect client handling of wrong server responses for Get streams (#882)

## [1.0.0-rc.23] - 2026-09-29

NeoFS API 2.27 features and a number of SDK API improvements.

New features:
 * `Object.ExpirationEpoch`/`Object.SetExpirationEpoch` methods for version-independent access to the expiration epoch system attribute (#254)
 * Versioned network map (#867)
 * ReplicateV2 inter-node API (#868)
 * Container revisions (#871, #874, #877)
 * Configurable pool session cache size (#870)
 * Nonce attribute (#873)
 * Simplified Init/Dial client API (#875, #876)

Behaviour changes:
 * `PrmDial.SetServerURI` now defaults to port 80 (`grpc`) or 443 (`grpcs`) when scheme is specified without a port (#646)
 * API version 2.27 is used by default now (#868)
 * Old object search API is deprecated and will be removed in the next release (#874)

Improvements:
 * Updated google.golang.org/grpc dependency from 1.83.1 to 1.83.2 (#869)

Bugs fixed:
 * Forbidden zero bytes not rejected in attributes (#859)
 * Missing network map validation during decode (#860)
 * `apistatus.UnrecognizedStatus` is not `apistatus.Error` (#649)

## [1.0.0-rc.22] - 2026-09-01

API 2.26 compatibility and optimizations, upgrade your applications to make
NeoFS interactions faster.

New features:
 * Local request signature configuration for client (#837, #845)
 * Single-signature requests following API 2.26 (#853)
 * Exported library for efficient protobuf handling (#858)

Behaviour changes:
 * GetRangeHash operation is removed from object API (#843)
 * TZ hash calculation is removed (#844)
 * API v2.26 used by default (#853)
 * Go 1.26+ required to build (#857)

Improvements:
 * More efficient buffer management for Head and Search APIs (#848)
 * More efficient request encoding for Put operations (#845)
 * Smaller buffers for non-payload requests (#850)
 * Larger GRPC buffers (#852)
 * Updated github.com/mr-tron/base58 dependency from v1.2.0 to v1.3.0 (#857)
 * Updated NeoGo dependency from 0.121.0 to 0.123.0 (#857, #862)
 * Updated go.uber.org/zap dependency from v1.27.1 to v1.28.0 (#857)
 * Updated google.golang.org/grpc dependency from v1.82.1 to v1.83.1 (#857)
 * Updated google.golang.org/protobuf dependency from v1.36.11 to v1.36.12 (#857)

Bugs fixed:
 * Potential buffer race in ObjectGetInit (#848)

## [1.0.0-rc.21] - 2026-07-30

A set of API 2.25 features and a number of optimizations affecting all
applications using NeoFS.

New features:
 * io.WriterTo interface support for object payload reader avoiding data copy (#818)
 * Extended range parameter for object GET (#826)
 * EACL record comment field support (#832)
 * Slicer callback to adjust header before sealing an object (#830)
 * io.ReaderFrom implementation for object payload writer avoiding data copy (#827)

Behaviour changes:
 * Response info callback deleted from client (#822)
 * EC chunk objects no longer require signature (#830)
 * SignerV2 interface removed from crypto library (#836)
 * Origin signatures are no longer generated/checked for API 2.25+ requests (#833, #841)
 * Client uses server API version if it's lower than the latest SDK version (#833)
 * API v2.25 used by default (#841)

Improvements:
 * Updated golang.org/x/net dependency from 0.50.0 to 0.55.0 (#820)
 * Updated golang.org/x/crypto dependency from 0.51.0 to 0.52.0 (#825)
 * Updated NeoGo dependency from 0.118.0 to 0.121.0 (#823)
 * Updated google.golang.org/grpc dependency from 1.79.3 to 1.82.1 (#834)
 * Object payload reader makes one data copy less (#835)
 * More effective GET/SEARCH/HEAD request encoding (#824, #838)

Bugs fixed:
 * Missing EC part hashes attribute definition (#840)

## [1.0.0-rc.20] - 2026-06-25

An update bringing API 2.24 feature.

New features:
 * Initial EACL can be specified for new container when it's created (#805)

Behaviour changes:
 * EACL CalculateAction API now returns 'final' flag instead of 'matched' (#814)

## [1.0.0-rc.19] - 2026-05-20

This version is compatible with API 2.23, it introduces ranged Get requests
and deprecates GetRangeHash and GetRange RPCs along with TZ hash.

New features:
 * Object Get call can handle ranges now (#812)

Behaviour changes:
 * TZ hash is deprecated (#802)
 * GetRangeHash functions are deprecated (#812)
 * GetRange functions are deprecated (#812)

Improvements:
 * Optimized locking for statistics package (#807)
 * Implemented io.WriterTo for object payload readers reducing data copies (#809)

Bugs fixed:
 * Get payload overflow not detected in some cases (#809)

## [1.0.0-rc.18] - 2026-03-26

This version is compatible with API 2.22, it introduces initial placement
policies and contains other relevant changes as well as a set of fixes for
v2 session tokens.

New features:
 * AuthUser() API for session tokens (#779)
 * Initial placement policies (#787)

Behaviour changes:
 * Protobuf field numbers are exported from the respective packages now (#783, #786)
 * Single-node pools are always healthy now (#794)
 * Session v2 token signature check is decoupled from Verify() method (#795)
 * `waiter` package is deprecated, it's no longer needed with API 2.21+ (#796)
 * `PrmObjectPutInit.SetCopiesNumber` option is deprecated as in API 2.22 (#798)
 * API 2.22 signature size limits are enforced (#800)

Improvements:
 * Support unsigned responses starting with API 2.22 (#717)
 * Go 1.25+ is required now (#792)
 * Updated NeoGo dependency to 0.118.0 (#792, #797)
 * Updated tzhash dependency to 1.8.4 (#792)
 * Updated zap dependency to 1.27.1 (#792)
 * Updated grpc dependency to 1.79.3 (#792, #799)
 * Updated protobuf dependency to 1.36.11 (#792)
 * Better error message for container duplication in session token v2 (#801)

Bugs fixed:
 * Container SetAttribute and RemoveAttribute verbs not supported by session token v2 properly (#781)
 * "Incorrect object identifier" for old objects (#780)
 * Too low allowed verb limit for session tokens v2 (#782)
 * Missing session token v2 field in RequestMetaHeader (#784)

## [1.0.0-rc.17] - 2026-02-04

This version is compatible with API 2.21, it introduces session tokens v2,
container attribute management API with a number of new well-known names and
synchronous container operations.

New features:
 * Container attibute management and new well-known attributes (#758, #763, #767, #770, #772)
 * Session token v2 (#750, #764, #768, #769, #762, #771, #773, #774, #775)
 * Three-way comparison methods for OID, CID and Address (#766)

Behaviour changes:
 * Synchronous container API (#759)
 * pool uses sliding window for error counting (#765)
 * object.New is more tailored to create new objects, InitCreation is deleted (#766)

Improvements:
 * Updated NeoGo dependency to 0.116.0 (#754, #776)
 * Updated golang.org/x/crypto dependency from 0.42.0 to 0.45.0 (#756)

Bugs fixed:
 * Incorrect Incomplete status handling (#755)

## [1.0.0-rc.16] - 2025-11-14

This version is compatible with API 2.20, the most important change is erasure
coding support that has experimental status for now and APIs can be updated
if it requires some fixes.

New features:
 * EC container placement policies (#736)

Improvements:
 * MaxSearchObjectsCount constant (#745)
 * NodeInfo.Capacity method (#746)
 * Better documentation for NodeInfo.Capacity and NodeInfo.Price (#747)
 * Object PUT and GET examples (#752)

Bugs fixed:
 * Potential panic in NodeInfo.Capacity and NodeInfo.Price (#747)

## [1.0.0-rc.15] - 2025-09-26

This version makes SDK compatible with API 2.19, removes all deprecated APIs
and brings updates to use Go 1.24+.

New features:
 * QuotaExceeded API status (#734)
 * pool.ErrUnhealthy error (#737)
 * Incomplete API status (#742)
 * BadRequest API status (#742)
 * Busy API status (#742)

Behaviour changes:
 * Removed P2P estimations API which is deprecated and unused (#732)
 * Removed all previously deprecated APIs (#738)

Improvements:
 * Go 1.24+ is required now (#743)
 * Updated NeoGo dependency to 0.113.0 (#743)

Bugs fixed:
 * panic in NetMap.ContainerNodes methods when the number of SELECTs exceeds the number of REPs (#735)
 * nil EACL targets and target subjects were not preserved in CopyTo methods (#738)

## [1.0.0-rc.14] - 2025-08-07

This version makes SDK compatible with API 2.18, cleans up some APIs and
fixes a number of bugs.

New features:
 * New (iter.Seq-style) iterator APIs for parameters and attributes (#694)
 * Client constructor reusing existing GRPC connection (#702)
 * N3 witnesses in requests and objects (#708)
 * Unsigned GET/HEAD response support (#719)
 * DecodeString() support for version.Version (#720)
 * Associate attribute support (#721)

Behaviour changes:
 * ExternalAddresses deprecation following API changes (#700)
 * object.NewAttribute returns instance instead of a pointer making it easier to use other APIs (#701)
 * SearchV2 checks are adjusted according to API changes (#712)
 * storagegroup package is gone because it's deprecated in API 2.18 (#723)
 * API 2.18 is used now by default (#721)

Improvements:
 * SearchObjects documentation update (#698)
 * EACL processing code allows for lazy header evaluation now (#716)

Bugs fixed:
 * Client.Dial waiting for more time than allowed by timeout configuration (#696)
 * Client panic on Close() call before Dial() (#706)
 * Slicer overriding object owner based on bearer token data (#710)
 * Incorrect buffer pool use by Client (#713)
 * Old objects with incorrect session tokens (missing lifetime settings) couldn't be processed correctly (#715, #727)
 * Link objects created by slicer could have doubled payload (#725)

## [1.0.0-rc.13] - 2025-03-06

The key change is the removal of `github.com/nspcc-dev/neofs-api-go/v2` module (#667).
When updating, app code may break in places importing components of this module.
However, it is expected that this will only affect the system code: regular apps
following the lib recommendations will most likely not require edits.

Several code elements have been marked as deprecated. It is strongly
recommended to update all places. All deprecated parts will be removed in the
upcoming major release.

New features:
 * eACL rules may subject NeoFS accounts now (#592)
 * various instance constructors are available now (#593, #598, #601, #602, #605, #612)
 * constant sizes of various IDs are exported now (#598)
 * tokens' lifetime claims are exported now (#612, #626)
 * eACL presence marker (#626)
 * node attributes' getter and setter are available now (#635)
 * `client.Client/SearchObjects` method calling new `ObjectService.SearchV2` API (#676, #682)

Behaviour changes:
 * all ID types are declared as arrays (#598)
 * several types have been affirmed `comparable` (#598, #601)
 * IDs consisting only of zeros are now prohibited (#607)
 * `client/Client.ReplicateObject` now works with object signature field (#622)
 * container JSON fields are verified on decoding now (#628)
 * payload of irregular objects is checked against the NeoFS protocol now (#629)
 * zero range objects ops now operate with the full payload (#685)
 * several reasonable limits are now imposed on storage policies (#686)
 * `pool/Pool.Close` returns an error and implements `io.Closer` now (#689)
 * minimal required Go is 1.23 now (#618, #688)

Improvements:
 * intra-system `audit` package is no longer present in the lib (#590)
 * Go tests may now easier change ID instance or randomize several ones (#590)
 * test randomizers are now error-free and no longer accept `testing.TB` (#590)
 * crypto test randomizers now provide more stuff out of the box (#590)
 * Go-compiled NeoFS API proto files are in this lib now (#591)
 * stable marshalling functionality is in this lib now (#588, #597)
 * enum string mapping is now pure-functional, `fmt.Stringer` is stabilized (#605, #629)
 * session token randomizers return return instances with valid lifetime now (#610)
 * node shortage error when applying storage policy can now be checked (#615)
 * connection pool no longer opens redundant sessions with storage nodes (#623)
 * invalid URI errors are caught faster and their causes are clear now (#636)
 * `client.Client` no longer sends requests with invalid signature (#641)
 * `object.Object` type works with owner ID by value (#634)
 * updated github.com/nspcc-dev/hrw/v2 dependency to v2.0.3 (#688)
 * updated github.com/nspcc-dev/neo-go dependency to v0.108.1 (#688)
 * updated github.com/nspcc-dev/tzhash dependency to v1.8.2 (#621)
 * updated github.com/antlr4-go/antlr/v4 dependency to v4.13.1 (#621)
 * updated google.golang.org/grpc dependency to v1.70.0 (#688)
 * updated google.golang.org/protobuf dependency to v1.36.5 (#688)
 * updated github.com/google/go-cmp dependency to v0.7.0 (#688)
 * updated github.com/stretchr/testify dependency to v1.10.0 (#688)
 * updated github.com/testcontainers/testcontainers-go dependency to v0.35.0 (#688)
 * updated golang.org/x/exp dependency to v0.0.0-20250210185358-939b2ce775ac (#688)
 * updated golang.org/x/crypto dependency to v0.31.0 (#668)
 * updated golang.org/x/sys dependency to v0.28.0 (#668)
 * updated golang.org/x/text dependency to v0.21.0 (#668)
 * updated github.com/docker/docker dependency to v26.1.5+incompatible (#619)
 * updated many indirect dependencies to their latest secure versions (#609)

Bugs fixed:
 * unknown `enum` field values are no longer lost on conversions (#593, #605, #629)
 * ID fields with incorrect byte len are no longer passed (#595)
 * `user/ID.DecodeString` method no longer passes invalid byte sequences (#598)
 * validity of tokens with unset lifetime at zero epoch (#612, #626)
 * bit-len of session verb types (#612)
 * duplicated node attributes are no longer passed (#627)
 * invalid EigenTrust alpha network parameter is no longer passed (#627)
 * invalid duration in `client.Client` statistics (#636)
 * response fields unchecked by `client.Client` (#641)
 * thread-unsafe random number generator used by `pool.Pool` concurrently (#643)
 * unclosed connections after `pool.Pool` close (#689)
 * `object/Object.Version` method return for unset version (#634)

## [1.0.0-rc.12] - 2024-05-29

RC12 brings some protocol updates, new dependencies and solves a number of
bugs. There are some very minor API changes, mostly it's compatible with
RC11. No further API changes are planned.

New features:
 * verified node domains support (#523)
 * LOCODE getters for node info (#534)
 * binary object replication support (#535, #565)
 * numeric matches for SEARCH queries (#550)
 * numeric matches for EACLs (#554, #573)
 * new split object scheme support (#543, #560, #566, #575)
 * explicit issuer field in bearer token, new SetSignature method (#564)
 * additional methods for things that were previously only provided by
   neofs-api-go module (#570)
 * container version getter (#581)

Behaviour changes:
 * minimal required Go is 1.20 now (#522, #559)
 * parameterized constructor for attributes (#528)
 * header size limit (#558)
 * removal of notification functionality (#557)

Improvements:
 * updated github.com/hashicorp/golang-lru dependency to v2.0.7 (#522, #527)
 * updated go.uber.org/zap dependency to v1.27.0 (#522, #559)
 * updated github.com/nspcc-dev/tzhash dependency to v1.7.2 (#524, #559)
 * buffer reuse in slicer (#525)
 * per-key node session caches in pool (#527)
 * updated github.com/nspcc-dev/hrw/v2 dependency to v2.0.1 (#529, #559)
 * buffer size hints for slicer (#539)
 * updated github.com/nspcc-dev/neo-go dependency to v0.106.0 (#559, #584)
 * updated google.golang.org/grpc dependency to v1.62.0 (#559)
 * updated google.golang.org/protobuf dependency to v1.33.0 (#559, #569)
 * updated golang.org/x/net dependency to 0.23.0 (#579)

Bugs fixed:
 * incorrect number of objectGetStream, objectRangeStream, objectPutStream,
   objectSearchStream events counted (#521)
 * error not returned from object writer in some cases (#521)
 * pool failed to restart temporary unhealthy clients (#521)
 * panic in xheaders handler (#582)

## [1.0.0-rc.11] - 2023-09-07

We've received some valuable feedback and improved some aspects of SDK API in
this release. Most of the changes are just extensions and only a few are
incompatible with the previous RC (except for scheduled deprecated Pool API
removal). Try it out and leave feedback. We don't currently have any API
changes planned, so this might become 1.0 as is (not counting documentation
improvements that will be done).

New features:
 * SignedData method for signed structures (#513)
 * CopyTo method for deep structure copies (#512)

Behaviour changes:
 * ObjectRangeInit and ObjectRangeInit unification between Client and Pool
   (#491)
 * removal of all deprecated Pool APIs (#491)
 * ObjectHead method now returns header instead of intermediate struct (#497)
 * ObjectListReader now returns error from Read instead of bool flag
 * Object's Sign/VerifySignature methods replacing
   CalculateAndSetSignature/VerifyIDSignature, harmonizing this API with other
   structures (#513)
 * System role is ignored in the eACL matcher now (#515)

Improvements:
 * extended integration tests (#467)
 * new well-known "Version" node attribute support (#490)
 * documentation and examples (#495, #511, #507, #509)
 * exported AttributeExpirationEpoch (#504)
 * methods to work with user's container and object attributes (#505, #508)
 * exported filter keys (#506)
 * Signature constructor (#508)
 * support for creation epoch/payload size search filters (#508)

Bugs fixed:
 * failing object upload via slicer in some cases (#486)
 * io.EOF returned from payload writer on Write instead of protocol-specific
   error (#498)
 * late session token updates leading to call failures in Pool (#503)

## [1.0.0-rc.10] - 2023-08-04

This RC is supposed to be the last one having this many changes. We don't have
any API changes planned now (except deprecated APIs removal), we're just
collecting feedback (for about a month) and improving the
documentation. Depending on the feedback we may release RC11 in September with
some cosmetic changes, but then a final 1.0 will be release. So please
consider RC10 as a real stable RC and provide feedback if any.

The most significant change in this new RC is unification of pool and client
APIs. For a long time they were developed pretty much independently leading to
differences in behavior and features, now that's fixed. Old pool APIs are
available in this release to simplify transition, but will be removed before
1.0. Another important thing to highlight is a new finalized slicer API that
can now do much more than the previous one and do it easier.

New features:
 * additional APIs for data get/set in session package (#447)
 * `waiter` package that implements waiting for asynchronous operations and
   works both with Client and Pool (#451)
 * statistics collection is available via callback both for Client and Pool
   now, `stat` package contains an old Pool statistics data collector (#453)
 * automatic session creation/use can be disabled for Pool now (#454)

Behaviour changes:
 * `container` package APIs using Container struct are now methods of the
   Container struct (#435)
 * container.CalculateIDFromBinary moved to container/id package (#435)
 * Pool provides a set of methods compliant with Client now, old methods are
   deprecated (#434, #450)
 * Client.ObjectPutInit now requires an object header to be provided (but you
   can write payload right after init, #434)
 * Client.ObjectGetInit immediately returns an object header now (#434)
 * `object` package APIs using Object struct are now methods of the
   Object struct (#457)
 * simplified `Pool` creation for flat node list (#456)
 * `ns` package is gone, please refer to neofs-contracts repository for new
   RPC bindings providing this and other functions (#460)
 * `relations` interface can work with both Client and Pool now (#455)
 * Signers are explicitly required in APIs that need them (#462)
 * Pool.SyncContainerWithNetwork is gone and client.SyncContainerWithNetwork
   can be used instead (#464)
 * ReadChunk method is no longer provided by the object's PayloadReader,
   please use plain Read (#473)
 * new user.Signer interface and structures binding Signer and user ID,
   removal of IDFromSigner and IDFromKey (#475, #481, #479)
 * client's ObjectWriter is compatible with io.WriteCloser now (#466)
 * completely reworked `slicer` that can be used in one-off mode with a simple
   function call or can reuse some context for a set of objects (#466, #481)

Improvements:
 * structures are no longer serialized when signing with StaticSigner (#436)
 * fail fast in Pool init if wrong node addresses are given (#471)
 * documentation updates (#469, #473)
 * optimized session creation in Pool (#468)
 * slicer performance optimizations (#466)
 * additional methods for Signature to avoid the need to use V2 structures in
   many cases (#479)
 * PublicKeyBytes helper for `crypto` package (#479)

Bugs fixed:
 * Pool.DeleteObject not working correctly (#440)
 * missing split info in the first child object produced by `slicer` (#463)
 * split info written into root object by `slicer` (#474)
 * incorrect min aggregation result in netmap placement function (#480)
 * excessive headers produced by `slicer` (#481)

## [1.0.0-rc.9] - 2023-05-29

A number of API simplifications (with ResolveNeoFSFailures being the most
important one) goes with this version of SDK as well as a very significant
change in the form of subnet support removal. Subnets are deprecated and to be
removed from the protocol (there are zero subnet users, so it doesn't affect
anyone), therefore SDK won't support them starting with this release.

Behaviour changes:
 * IsErr* functions are removed from client, please use standard errors.Is (#407)
 * ResolveNeoFSFailures is removed from the client, all protocol errors are
   translated into Go errors and returns as errors, (that can be used with
   errors.Is or errors.As to detect NeoFS API-level problems, #413)
 * client no longer panics on invalid parameters (#414, #422)
 * RFC6979 signer is mandatory for container-specific operations, so it's
   also mandatory for default client/pool use (but can be overridden for
   specific operation if needed, #418)
 * apistatus package now provides ErrorFromV2/ErrorToV2 functions to translate
   v2 API statuses into/from errors, IsSuccessful/ErrToStatus/ErrFromStatus
   functions are gone (and not needed after ResolveNeoFSFailures change, #419)
 * removal of subnet support (#420)
 * Client methods now accept mandatory paramerters as explicit arguments (not
   hidden in Prm* structures, #424, #425)
 * Client methods now return plain resulting structures where possible (#426)

Improvements:
 * oid.Address can be passed directly into PrmObject* structs (#408)
 * object.Range can be passed directly into the PrmObjectRange (#408)
 * proper handling of protocol violations in the client (#410)
 * updated tzhash dependency (#415)
 * better error handling for some conversions (#423)

Bugs fixed:
 * broken object metadata produced by slicer code in some cases (#427)

## [1.0.0-rc.8] - 2023-04-27

We've reworked the way we handle keys in the SDK and added an experimental API
simplifying object creation. Pools were also improved and a number of other
minor enhancements are included in this release as well. Try it in your
applications and leave your feedback in issues, we need it to make 1.0.0 a
really good release for all NeoFS use cases.

New features:
 * object/relations package for large (splitted) object data handling (#360, #348)
 * pool can now accept stream operations timeout parameter (#364)
 * pool can also accept callbacks to be invoked after every client response (#365)
 * additional marshaling/unmarshaling methods for accounting.Decimal,
   netmap.NetworkInfo and version.Version (#378)
 * it's possible to get a single client from a pool now (#388)
 * object.SearchFilters now provide more convenient APIs to search for object
   by their hashes (#386)
 * experimental client-side API for object creation (and slicing large inputs
   into split objects, #382)

Behaviour changes:
 * ns.ResolveContainerName changed to ns.ResolveContainerName with more
   specific input type (#356)
 * pool.ErrPoolClientUnhealthy is no longer exported (#358)
 * deprecated object.RawObject type is gone (#387)
 * pools no longer use default session tokens for read operations (they're not
   required technically, #363)
 * Go 1.18+ is required now (#394)
 * enumeration types in eacl and object packages now have
   EncodeToString/DecodeString methods replacing String/FromString for
   serialization; String is still available, but it's not guaranteed to be
   compatible across versions (#393)
 * signing APIs no longer require a specific key, it can be provided in a
   Signer wrapper (with different schemes) or a crypto.StaticSigner can be
   used for signatures calculated outside of the SDK (#398, #401)
 * (NetMap).PlacementVectors and (NetMap).ContainerNodes APIs now use more
   specific types simplifying their use (#396)

Improvements:
 * pool can work with some nodes being inaccessible now (#358)
 * unified error messages in the client/status package (#369)
 * documentation updates (#370, #392, #396)
 * updated NeoGo, ANTLR, zap, golang-lru dependencies (#372)
 * (*Client).ContainerSetEACL method now checks CID internally before
   generating a request to send to the network (#389)
 * neofs-api-go signature package is no longer required (#401)

Bugs fixed:
 * pool.DeleteObject now correctly handles large (splitted) objects (#360)
 * object structure problems are no longer considered as connection problems
   by the pool (#374)
 * private key used as a part of a map key in the pool (#401)

## pre-v1.0.0-rc.8

See git log.

[1.0.0-rc.25]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.24...v1.0.0-rc.25
[1.0.0-rc.24]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.23...v1.0.0-rc.24
[1.0.0-rc.23]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.22...v1.0.0-rc.23
[1.0.0-rc.22]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.21...v1.0.0-rc.22
[1.0.0-rc.21]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.20...v1.0.0-rc.21
[1.0.0-rc.20]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.19...v1.0.0-rc.20
[1.0.0-rc.19]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.18...v1.0.0-rc.19
[1.0.0-rc.18]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.17...v1.0.0-rc.18
[1.0.0-rc.17]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.16...v1.0.0-rc.17
[1.0.0-rc.16]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.15...v1.0.0-rc.16
[1.0.0-rc.15]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.14...v1.0.0-rc.15
[1.0.0-rc.14]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.13...v1.0.0-rc.14
[1.0.0-rc.13]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.12...v1.0.0-rc.13
[1.0.0-rc.12]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.11...v1.0.0-rc.12
[1.0.0-rc.11]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.10...v1.0.0-rc.11
[1.0.0-rc.10]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.9...v1.0.0-rc.10
[1.0.0-rc.9]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.8...v1.0.0-rc.9
[1.0.0-rc.8]: https://github.com/nspcc-dev/neofs-sdk-go/compare/v1.0.0-rc.7...v1.0.0-rc.8

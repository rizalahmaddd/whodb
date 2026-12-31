export type Maybe<T> = T | null;
export type InputMaybe<T> = Maybe<T>;
/** All built-in and custom scalars, mapped to their actual values */
export type Scalars = {
  ID: { input: string; output: string; }
  String: { input: string; output: string; }
  Boolean: { input: boolean; output: boolean; }
  Int: { input: number; output: number; }
  Float: { input: number; output: number; }
  Upload: { input: unknown; output: unknown; }
};

export type AiChatDecision = {
  __typename?: 'AIChatDecision';
  Model: Scalars['String']['output'];
  Query: Scalars['String']['output'];
  Questions: Array<AiDecisionQuestion>;
  Truncated: Scalars['Boolean']['output'];
};

export type AiChatMessage = {
  __typename?: 'AIChatMessage';
  Decision?: Maybe<AiChatDecision>;
  RequiresConfirmation: Scalars['Boolean']['output'];
  Result?: Maybe<RowsResult>;
  Text: Scalars['String']['output'];
  Type: Scalars['String']['output'];
};

export type AiDecisionAnswer = {
  __typename?: 'AIDecisionAnswer';
  Choice?: Maybe<Scalars['String']['output']>;
  ChoiceProbabilities?: Maybe<Array<AiDecisionChoiceProbability>>;
  Confidence?: Maybe<Scalars['Float']['output']>;
  Name: Scalars['String']['output'];
  Probability?: Maybe<Scalars['Float']['output']>;
  Score?: Maybe<Scalars['Float']['output']>;
  ScoreProbabilities?: Maybe<Array<AiDecisionScoreProbability>>;
  Type: AiDecisionAnswerType;
};

export enum AiDecisionAnswerType {
  Choice = 'Choice',
  Predicate = 'Predicate',
  Refusal = 'Refusal',
  Score = 'Score'
}

export type AiDecisionChoice = {
  __typename?: 'AIDecisionChoice';
  Description?: Maybe<Scalars['String']['output']>;
  Value: Scalars['String']['output'];
};

export type AiDecisionChoiceInput = {
  Description?: InputMaybe<Scalars['String']['input']>;
  Value: Scalars['String']['input'];
};

export type AiDecisionChoiceProbability = {
  __typename?: 'AIDecisionChoiceProbability';
  Probability: Scalars['Float']['output'];
  Value: Scalars['String']['output'];
};

export type AiDecisionInput = {
  Endpoint?: InputMaybe<Scalars['String']['input']>;
  Input: Scalars['String']['input'];
  Model: Scalars['String']['input'];
  ModelType: Scalars['String']['input'];
  ProviderId?: InputMaybe<Scalars['String']['input']>;
  Questions: Array<AiDecisionQuestionInput>;
  Token?: InputMaybe<Scalars['String']['input']>;
};

export type AiDecisionLevel = {
  __typename?: 'AIDecisionLevel';
  Description?: Maybe<Scalars['String']['output']>;
  Label: Scalars['String']['output'];
};

export type AiDecisionLevelInput = {
  Description?: InputMaybe<Scalars['String']['input']>;
  Label: Scalars['String']['input'];
};

export type AiDecisionQuestion = {
  __typename?: 'AIDecisionQuestion';
  Choices?: Maybe<Array<AiDecisionChoice>>;
  Instructions: Scalars['String']['output'];
  Levels?: Maybe<Array<AiDecisionLevel>>;
  Name: Scalars['String']['output'];
  Type: AiDecisionQuestionType;
};

export type AiDecisionQuestionInput = {
  Choices?: InputMaybe<Array<AiDecisionChoiceInput>>;
  Instructions: Scalars['String']['input'];
  Levels?: InputMaybe<Array<AiDecisionLevelInput>>;
  Name: Scalars['String']['input'];
  Type: AiDecisionQuestionType;
};

export enum AiDecisionQuestionType {
  Choice = 'Choice',
  Predicate = 'Predicate',
  Score = 'Score'
}

export type AiDecisionResponse = {
  __typename?: 'AIDecisionResponse';
  Answers: Array<AiDecisionAnswer>;
};

export type AiDecisionScoreProbability = {
  __typename?: 'AIDecisionScoreProbability';
  Label: Scalars['String']['output'];
  Probability: Scalars['Float']['output'];
  Value: Scalars['Int']['output'];
};

export type AiProvider = {
  __typename?: 'AIProvider';
  Icon?: Maybe<Scalars['String']['output']>;
  IsEnvironmentDefined: Scalars['Boolean']['output'];
  IsGeneric: Scalars['Boolean']['output'];
  Name: Scalars['String']['output'];
  ProviderId: Scalars['String']['output'];
  Type: Scalars['String']['output'];
};

export type AtomicWhereCondition = {
  ColumnType: Scalars['String']['input'];
  Key: Scalars['String']['input'];
  Operator: Scalars['String']['input'];
  Value: Scalars['String']['input'];
};

export type ChatInput = {
  Model: Scalars['String']['input'];
  PreviousConversation: Scalars['String']['input'];
  Query: Scalars['String']['input'];
  Token?: InputMaybe<Scalars['String']['input']>;
};

export type Column = {
  __typename?: 'Column';
  IsForeignKey: Scalars['Boolean']['output'];
  IsPrimary: Scalars['Boolean']['output'];
  Length?: Maybe<Scalars['Int']['output']>;
  MetadataFidelity: SourceMetadataFidelity;
  Name: Scalars['String']['output'];
  Precision?: Maybe<Scalars['Int']['output']>;
  ReferencedColumn?: Maybe<Scalars['String']['output']>;
  ReferencedTable?: Maybe<Scalars['String']['output']>;
  Scale?: Maybe<Scalars['Int']['output']>;
  Type: Scalars['String']['output'];
};

export type ColumnCreationCapabilities = {
  __typename?: 'ColumnCreationCapabilities';
  CheckMinMax: Scalars['Boolean']['output'];
  CheckValues: Scalars['Boolean']['output'];
  CompositePrimaryKey: Scalars['Boolean']['output'];
  DefaultValue: Scalars['Boolean']['output'];
  ForeignKey: Scalars['Boolean']['output'];
  Identity: Scalars['Boolean']['output'];
  Nullable: Scalars['Boolean']['output'];
  PrimaryKey: Scalars['Boolean']['output'];
  Types: Scalars['Boolean']['output'];
  Unique: Scalars['Boolean']['output'];
};

export type ColumnCreationLabels = {
  __typename?: 'ColumnCreationLabels';
  CheckMax: Scalars['String']['output'];
  CheckMin: Scalars['String']['output'];
  CheckValues: Scalars['String']['output'];
  DefaultValue: Scalars['String']['output'];
  ForeignKey: Scalars['String']['output'];
  Identity: Scalars['String']['output'];
  Nullable: Scalars['String']['output'];
  PrimaryKey: Scalars['String']['output'];
  Unique: Scalars['String']['output'];
};

export type ColumnDefinitionInput = {
  CheckMax?: InputMaybe<Scalars['Float']['input']>;
  CheckMin?: InputMaybe<Scalars['Float']['input']>;
  CheckValues?: InputMaybe<Array<Scalars['String']['input']>>;
  DefaultValue?: InputMaybe<Scalars['String']['input']>;
  ForeignKey?: InputMaybe<ForeignKeyDefinitionInput>;
  Identity: Scalars['Boolean']['input'];
  Name: Scalars['String']['input'];
  Nullable?: InputMaybe<Scalars['Boolean']['input']>;
  Primary: Scalars['Boolean']['input'];
  Type: Scalars['String']['input'];
  Unique: Scalars['Boolean']['input'];
};

export type CreationOptionDefinition = {
  __typename?: 'CreationOptionDefinition';
  Key: Scalars['String']['output'];
  Label: Scalars['String']['output'];
  Required: Scalars['Boolean']['output'];
  Values: Array<Scalars['String']['output']>;
};

export enum DataShape {
  Content = 'Content',
  Document = 'Document',
  Graph = 'Graph',
  Metadata = 'Metadata',
  Tabular = 'Tabular'
}

export type ForeignKeyDefinition = {
  __typename?: 'ForeignKeyDefinition';
  Column: Scalars['String']['output'];
  Table: Scalars['String']['output'];
};

export type ForeignKeyDefinitionInput = {
  Column: Scalars['String']['input'];
  Table: Scalars['String']['input'];
};

export type GenerateChatTitleInput = {
  Endpoint?: InputMaybe<Scalars['String']['input']>;
  Model: Scalars['String']['input'];
  ModelType: Scalars['String']['input'];
  ProviderId?: InputMaybe<Scalars['String']['input']>;
  Query: Scalars['String']['input'];
  SessionId?: InputMaybe<Scalars['String']['input']>;
  Token?: InputMaybe<Scalars['String']['input']>;
};

export type GenerateChatTitleResponse = {
  __typename?: 'GenerateChatTitleResponse';
  Title: Scalars['String']['output'];
};

export type GraphUnit = {
  __typename?: 'GraphUnit';
  Relations: Array<GraphUnitRelationship>;
  Unit: SourceObject;
};

export type GraphUnitRelationship = {
  __typename?: 'GraphUnitRelationship';
  MetadataFidelity: SourceMetadataFidelity;
  Name: Scalars['String']['output'];
  Relationship: GraphUnitRelationshipType;
  SourceColumn?: Maybe<Scalars['String']['output']>;
  TargetColumn?: Maybe<Scalars['String']['output']>;
};

export enum GraphUnitRelationshipType {
  ManyToMany = 'ManyToMany',
  ManyToOne = 'ManyToOne',
  OneToMany = 'OneToMany',
  OneToOne = 'OneToOne',
  Unknown = 'Unknown'
}

export type HealthStatus = {
  __typename?: 'HealthStatus';
  Database: Scalars['String']['output'];
  Server: Scalars['String']['output'];
};

export type ImportColumnMapping = {
  Skip: Scalars['Boolean']['input'];
  SourceColumn: Scalars['String']['input'];
  TargetColumn?: InputMaybe<Scalars['String']['input']>;
};

export type ImportColumnMappingPreview = {
  __typename?: 'ImportColumnMappingPreview';
  SourceColumn: Scalars['String']['output'];
  TargetColumn: Scalars['String']['output'];
};

export enum ImportFileFormat {
  Csv = 'CSV',
  Excel = 'EXCEL'
}

export type ImportFileInput = {
  AllowAutoGenerated?: InputMaybe<Scalars['Boolean']['input']>;
  File: Scalars['Upload']['input'];
  Mapping: Array<ImportColumnMapping>;
  Mode: ImportMode;
  Options: ImportFileOptions;
  Ref: SourceObjectRefInput;
};

export type ImportFileOptions = {
  Delimiter?: InputMaybe<Scalars['String']['input']>;
  Format: ImportFileFormat;
  Sheet?: InputMaybe<Scalars['String']['input']>;
};

export enum ImportMode {
  Append = 'APPEND',
  Overwrite = 'OVERWRITE',
  Upsert = 'UPSERT'
}

export type ImportPreview = {
  __typename?: 'ImportPreview';
  AutoGeneratedColumns: Array<Scalars['String']['output']>;
  Columns: Array<Scalars['String']['output']>;
  Mapping?: Maybe<Array<ImportColumnMappingPreview>>;
  RequiresAllowAutoGenerated: Scalars['Boolean']['output'];
  Rows: Array<Array<Scalars['String']['output']>>;
  Sheet?: Maybe<Scalars['String']['output']>;
  Truncated: Scalars['Boolean']['output'];
  ValidationError?: Maybe<Scalars['String']['output']>;
};

export type ImportResult = {
  __typename?: 'ImportResult';
  Detail?: Maybe<Scalars['String']['output']>;
  Message: Scalars['String']['output'];
  Status: Scalars['Boolean']['output'];
};

export type ImportSqlInput = {
  File?: InputMaybe<Scalars['Upload']['input']>;
  Filename?: InputMaybe<Scalars['String']['input']>;
  Script?: InputMaybe<Scalars['String']['input']>;
};

export type MockDataDependencyAnalysis = {
  __typename?: 'MockDataDependencyAnalysis';
  Error?: Maybe<Scalars['String']['output']>;
  GenerationOrder: Array<Scalars['String']['output']>;
  OverwriteError?: Maybe<Scalars['String']['output']>;
  OverwriteTables: Array<Scalars['String']['output']>;
  Tables: Array<MockDataTableInfo>;
  TotalRows: Scalars['Int']['output'];
  Warnings: Array<Scalars['String']['output']>;
};

export type MockDataGenerationInput = {
  FkDensityRatio?: InputMaybe<Scalars['Int']['input']>;
  Method: Scalars['String']['input'];
  OverwriteExisting: Scalars['Boolean']['input'];
  Ref: SourceObjectRefInput;
  RowCount: Scalars['Int']['input'];
};

export type MockDataGenerationStatus = {
  __typename?: 'MockDataGenerationStatus';
  AmountGenerated: Scalars['Int']['output'];
  Details?: Maybe<Array<MockDataTableDetail>>;
};

export type MockDataTableDetail = {
  __typename?: 'MockDataTableDetail';
  RowsGenerated: Scalars['Int']['output'];
  Table: Scalars['String']['output'];
  UsedExistingData: Scalars['Boolean']['output'];
};

export type MockDataTableInfo = {
  __typename?: 'MockDataTableInfo';
  IsBlocked: Scalars['Boolean']['output'];
  RowsToGenerate: Scalars['Int']['output'];
  Table: Scalars['String']['output'];
  UsesExistingData: Scalars['Boolean']['output'];
};

export type Mutation = {
  __typename?: 'Mutation';
  AddSourceRow: StatusResponse;
  CancelSourceBackupUpload: StatusResponse;
  ChangeSourceRole: SourceRoleChangeResult;
  CreateSourceObject: StatusResponse;
  CreateSourceObjectFromDefinition: StatusResponse;
  DeleteSourceBackup: StatusResponse;
  DeleteSourceRow: StatusResponse;
  DeleteSourceSchedule: StatusResponse;
  DeleteSourceSync: StatusResponse;
  DeleteSourceSyncProfile: StatusResponse;
  DeleteSourceTask: StatusResponse;
  EnableSourceStatementStats: StatusResponse;
  EndSourceServerSession: StatusResponse;
  ExecuteConfirmedSQL: AiChatMessage;
  ExportSourceConnection: Array<Record>;
  FinishSourceBackupUpload: SourceBackup;
  GenerateChatTitle: GenerateChatTitleResponse;
  GenerateMockData: MockDataGenerationStatus;
  ImportPreview: ImportPreview;
  ImportSQL: ImportResult;
  ImportSourceObjectFile: ImportResult;
  LoginSource: SourceLoginResponse;
  LoginWithSourceProfile: StatusResponse;
  Logout: StatusResponse;
  RemoveSourceConnection: StatusResponse;
  RenameSourceConnection: StatusResponse;
  ResetSourceStatementStats: StatusResponse;
  ResumeSourceSync: SourceSyncJob;
  RetrySourceTask: SourceTask;
  RunAIDecision: AiDecisionResponse;
  RunSourceSchedule: SourceTask;
  SaveSourceSchedule: SourceSchedule;
  SaveSourceSyncProfile: SourceSyncProfile;
  SetSourceConnectionReadOnly: StatusResponse;
  SetSourceScheduleEnabled: StatusResponse;
  StartSourceBackupUpload: Scalars['String']['output'];
  StartSourceSync: SourceSyncJob;
  StartSourceTask: SourceTask;
  StopSourceSync: SourceSyncJob;
  StopSourceTask: SourceTask;
  TestSourceConnection: StatusResponse;
  UpdateSettings: StatusResponse;
  UpdateSourceObject: StatusResponse;
  WriteSourceSync: SourceSyncJob;
};


export type MutationAddSourceRowArgs = {
  ref: SourceObjectRefInput;
  values: Array<RecordInput>;
};


export type MutationCancelSourceBackupUploadArgs = {
  id: Scalars['String']['input'];
};


export type MutationChangeSourceRoleArgs = {
  change: SourceRoleChangeInput;
  connectionId: Scalars['String']['input'];
};


export type MutationCreateSourceObjectArgs = {
  fields: Array<RecordInput>;
  name: Scalars['String']['input'];
  parent?: InputMaybe<SourceObjectRefInput>;
};


export type MutationCreateSourceObjectFromDefinitionArgs = {
  definition: SourceObjectDefinitionInput;
  parent?: InputMaybe<SourceObjectRefInput>;
};


export type MutationDeleteSourceBackupArgs = {
  id: Scalars['String']['input'];
};


export type MutationDeleteSourceRowArgs = {
  ref: SourceObjectRefInput;
  values: Array<RecordInput>;
};


export type MutationDeleteSourceScheduleArgs = {
  id: Scalars['String']['input'];
};


export type MutationDeleteSourceSyncArgs = {
  id: Scalars['String']['input'];
};


export type MutationDeleteSourceSyncProfileArgs = {
  id: Scalars['String']['input'];
};


export type MutationDeleteSourceTaskArgs = {
  id: Scalars['String']['input'];
};


export type MutationEnableSourceStatementStatsArgs = {
  side: SourceSyncSideInput;
};


export type MutationEndSourceServerSessionArgs = {
  connectionId: Scalars['String']['input'];
  pid: Scalars['Int']['input'];
  startedAt: Scalars['String']['input'];
  terminate: Scalars['Boolean']['input'];
};


export type MutationExecuteConfirmedSqlArgs = {
  operationType: Scalars['String']['input'];
  query: Scalars['String']['input'];
};


export type MutationExportSourceConnectionArgs = {
  id: Scalars['String']['input'];
  includeSecrets: Scalars['Boolean']['input'];
};


export type MutationFinishSourceBackupUploadArgs = {
  id: Scalars['String']['input'];
};


export type MutationGenerateChatTitleArgs = {
  input: GenerateChatTitleInput;
};


export type MutationGenerateMockDataArgs = {
  input: MockDataGenerationInput;
};


export type MutationImportPreviewArgs = {
  file: Scalars['Upload']['input'];
  options: ImportFileOptions;
  ref?: InputMaybe<SourceObjectRefInput>;
  useHeaderMapping?: InputMaybe<Scalars['Boolean']['input']>;
};


export type MutationImportSqlArgs = {
  input: ImportSqlInput;
};


export type MutationImportSourceObjectFileArgs = {
  input: ImportFileInput;
};


export type MutationLoginSourceArgs = {
  credentials: SourceLoginInput;
};


export type MutationLoginWithSourceProfileArgs = {
  profile: SourceProfileLoginInput;
};


export type MutationRemoveSourceConnectionArgs = {
  id: Scalars['String']['input'];
};


export type MutationRenameSourceConnectionArgs = {
  id: Scalars['String']['input'];
  name: Scalars['String']['input'];
};


export type MutationResetSourceStatementStatsArgs = {
  side: SourceSyncSideInput;
};


export type MutationResumeSourceSyncArgs = {
  id: Scalars['String']['input'];
};


export type MutationRetrySourceTaskArgs = {
  id: Scalars['String']['input'];
};


export type MutationRunAiDecisionArgs = {
  input: AiDecisionInput;
};


export type MutationRunSourceScheduleArgs = {
  id: Scalars['String']['input'];
};


export type MutationSaveSourceScheduleArgs = {
  schedule: SourceScheduleInput;
};


export type MutationSaveSourceSyncProfileArgs = {
  from: SourceSyncSideInput;
  name: Scalars['String']['input'];
  setup: Scalars['String']['input'];
  to: SourceSyncSideInput;
};


export type MutationSetSourceConnectionReadOnlyArgs = {
  id: Scalars['String']['input'];
  readOnly: Scalars['Boolean']['input'];
};


export type MutationSetSourceScheduleEnabledArgs = {
  enabled: Scalars['Boolean']['input'];
  id: Scalars['String']['input'];
};


export type MutationStartSourceBackupUploadArgs = {
  connectionId: Scalars['String']['input'];
  name: Scalars['String']['input'];
};


export type MutationStartSourceSyncArgs = {
  confirmation?: InputMaybe<Scalars['String']['input']>;
  from: SourceSyncSideInput;
  request: SourceSyncRequestInput;
  to: SourceSyncSideInput;
};


export type MutationStartSourceTaskArgs = {
  task: SourceTaskInput;
};


export type MutationStopSourceSyncArgs = {
  id: Scalars['String']['input'];
};


export type MutationStopSourceTaskArgs = {
  id: Scalars['String']['input'];
};


export type MutationTestSourceConnectionArgs = {
  credentials: SourceLoginInput;
};


export type MutationUpdateSettingsArgs = {
  newSettings: SettingsConfigInput;
};


export type MutationUpdateSourceObjectArgs = {
  ref: SourceObjectRefInput;
  updatedColumns: Array<Scalars['String']['input']>;
  values: Array<RecordInput>;
};


export type MutationWriteSourceSyncArgs = {
  confirmation?: InputMaybe<Scalars['String']['input']>;
  id: Scalars['String']['input'];
  options: SourceSyncOptionsInput;
};

export type ObjectCreationMetadata = {
  __typename?: 'ObjectCreationMetadata';
  ColumnCapabilities: ColumnCreationCapabilities;
  ColumnLabels: ColumnCreationLabels;
  ObjectKind: SourceObjectKind;
  RequiresColumns: Scalars['Boolean']['output'];
  Supported: Scalars['Boolean']['output'];
  TableCapabilities: TableCreationCapabilities;
  TableOptions: Array<CreationOptionDefinition>;
  TypeDefinitions: Array<TypeDefinition>;
};

export type OperationWhereCondition = {
  Children: Array<WhereCondition>;
};

export type Query = {
  __typename?: 'Query';
  AIDecisionModels: Array<Scalars['String']['output']>;
  AIModel: Array<Scalars['String']['output']>;
  AIProviders: Array<AiProvider>;
  AnalyzeMockDataDependencies: MockDataDependencyAnalysis;
  Health: HealthStatus;
  MockDataMaxRowCount: Scalars['Int']['output'];
  RunSourceQuery: RowsResult;
  SSLStatus?: Maybe<SslStatus>;
  SettingsConfig: SettingsConfig;
  SourceBackups: Array<SourceBackup>;
  SourceColumns: Array<Column>;
  SourceColumnsBatch: Array<SourceObjectColumns>;
  SourceConnections: Array<SourceConnection>;
  SourceContent?: Maybe<SourceContent>;
  SourceDatabaseHealth: SourceDatabaseHealth;
  SourceDatabases: Array<SourceDatabase>;
  SourceFieldConstraints: Array<SourceFieldConstraints>;
  SourceFieldOptions: Array<Scalars['String']['output']>;
  SourceGraph: Array<GraphUnit>;
  SourceNameSearch: SourceNameSearch;
  SourceObject?: Maybe<SourceObject>;
  SourceObjectCreationMetadata: ObjectCreationMetadata;
  SourceObjects: Array<SourceObject>;
  SourceProfiles: Array<SourceProfile>;
  SourceQueryPlan: Scalars['String']['output'];
  SourceQuerySuggestions: Array<SourceQuerySuggestion>;
  SourceRolePlan: Array<SourceRoleStatement>;
  SourceRoles: Array<SourceRole>;
  SourceRows: RowsResult;
  SourceSchedules: Array<SourceSchedule>;
  SourceServerActivity: SourceServerActivity;
  SourceSession?: Maybe<SourceSession>;
  SourceSessionMetadata?: Maybe<SourceSessionMetadata>;
  SourceStatementStats: SourceStatementStats;
  SourceSyncDifferences: Array<SourceSyncDifference>;
  SourceSyncJob: SourceSyncJob;
  SourceSyncJobs: Array<SourceSyncJob>;
  SourceSyncPlan: SourceSyncPlan;
  SourceSyncProfiles: Array<SourceSyncProfile>;
  SourceSyncQuery: SourceSyncQueryResult;
  SourceSyncRowDifferences: SourceSyncRowPage;
  SourceSyncTables: Array<SourceSyncTable>;
  SourceTask: SourceTask;
  SourceTasks: Array<SourceTask>;
  SourceTypes: Array<SourceType>;
  UpdateInfo: UpdateInfo;
  Version: Scalars['String']['output'];
};


export type QueryAiDecisionModelsArgs = {
  modelType: Scalars['String']['input'];
};


export type QueryAiModelArgs = {
  modelType: Scalars['String']['input'];
  providerId?: InputMaybe<Scalars['String']['input']>;
  token?: InputMaybe<Scalars['String']['input']>;
};


export type QueryAnalyzeMockDataDependenciesArgs = {
  fkDensityRatio?: InputMaybe<Scalars['Int']['input']>;
  ref: SourceObjectRefInput;
  rowCount: Scalars['Int']['input'];
};


export type QueryRunSourceQueryArgs = {
  query: Scalars['String']['input'];
};


export type QuerySourceColumnsArgs = {
  ref: SourceObjectRefInput;
};


export type QuerySourceColumnsBatchArgs = {
  refs: Array<SourceObjectRefInput>;
};


export type QuerySourceContentArgs = {
  ref: SourceObjectRefInput;
};


export type QuerySourceDatabaseHealthArgs = {
  side: SourceSyncSideInput;
};


export type QuerySourceDatabasesArgs = {
  connectionId: Scalars['String']['input'];
};


export type QuerySourceFieldConstraintsArgs = {
  ref: SourceObjectRefInput;
};


export type QuerySourceFieldOptionsArgs = {
  fieldKey: Scalars['String']['input'];
  sourceType: Scalars['String']['input'];
  values?: InputMaybe<Array<RecordInput>>;
};


export type QuerySourceGraphArgs = {
  ref?: InputMaybe<SourceObjectRefInput>;
};


export type QuerySourceNameSearchArgs = {
  connectionId: Scalars['String']['input'];
  databases: Array<Scalars['String']['input']>;
  term: Scalars['String']['input'];
};


export type QuerySourceObjectArgs = {
  ref: SourceObjectRefInput;
};


export type QuerySourceObjectCreationMetadataArgs = {
  parent?: InputMaybe<SourceObjectRefInput>;
};


export type QuerySourceObjectsArgs = {
  kinds?: InputMaybe<Array<SourceObjectKind>>;
  parent?: InputMaybe<SourceObjectRefInput>;
};


export type QuerySourceQueryPlanArgs = {
  analyze: Scalars['Boolean']['input'];
  query: Scalars['String']['input'];
  side: SourceSyncSideInput;
};


export type QuerySourceQuerySuggestionsArgs = {
  ref?: InputMaybe<SourceObjectRefInput>;
};


export type QuerySourceRolePlanArgs = {
  change: SourceRoleChangeInput;
  connectionId: Scalars['String']['input'];
};


export type QuerySourceRolesArgs = {
  connectionId: Scalars['String']['input'];
};


export type QuerySourceRowsArgs = {
  pageOffset: Scalars['Int']['input'];
  pageSize: Scalars['Int']['input'];
  ref: SourceObjectRefInput;
  sort?: InputMaybe<Array<SortCondition>>;
  where?: InputMaybe<WhereCondition>;
};


export type QuerySourceServerActivityArgs = {
  connectionId: Scalars['String']['input'];
};


export type QuerySourceStatementStatsArgs = {
  order: SourceStatementOrder;
  side: SourceSyncSideInput;
};


export type QuerySourceSyncDifferencesArgs = {
  from: SourceSyncSideInput;
  to: SourceSyncSideInput;
};


export type QuerySourceSyncJobArgs = {
  id: Scalars['String']['input'];
};


export type QuerySourceSyncPlanArgs = {
  copyTables?: InputMaybe<Array<Scalars['String']['input']>>;
  from: SourceSyncSideInput;
  items: Array<Scalars['String']['input']>;
  to: SourceSyncSideInput;
};


export type QuerySourceSyncQueryArgs = {
  from: SourceSyncSideInput;
  query: Scalars['String']['input'];
  to: SourceSyncSideInput;
};


export type QuerySourceSyncRowDifferencesArgs = {
  after?: InputMaybe<Scalars['String']['input']>;
  id: Scalars['String']['input'];
  table: Scalars['Int']['input'];
};


export type QuerySourceSyncTablesArgs = {
  from: SourceSyncSideInput;
  to: SourceSyncSideInput;
};


export type QuerySourceTaskArgs = {
  id: Scalars['String']['input'];
};


export type QuerySourceTasksArgs = {
  kinds?: InputMaybe<Array<SourceTaskKind>>;
};

export type Record = {
  __typename?: 'Record';
  Key: Scalars['String']['output'];
  Value: Scalars['String']['output'];
};

export type RecordInput = {
  Extra?: InputMaybe<Array<RecordInput>>;
  Key: Scalars['String']['input'];
  Value: Scalars['String']['input'];
};

export type RowsResult = {
  __typename?: 'RowsResult';
  Columns: Array<Column>;
  DisableUpdate: Scalars['Boolean']['output'];
  Rows: Array<Array<Scalars['String']['output']>>;
  TotalCount: Scalars['Int']['output'];
};

export type SslStatus = {
  __typename?: 'SSLStatus';
  IsEnabled: Scalars['Boolean']['output'];
  Mode: Scalars['String']['output'];
};

export type SettingsConfig = {
  __typename?: 'SettingsConfig';
  DisableCredentialForm: Scalars['Boolean']['output'];
  EnableNewUI: Scalars['Boolean']['output'];
  MaxPageSize: Scalars['Int']['output'];
  MetricsEnabled?: Maybe<Scalars['Boolean']['output']>;
};

export type SettingsConfigInput = {
  MetricsEnabled?: InputMaybe<Scalars['String']['input']>;
};

export type SortCondition = {
  Column: Scalars['String']['input'];
  Direction: SortDirection;
};

export enum SortDirection {
  Asc = 'ASC',
  Desc = 'DESC'
}

export enum SourceAccessLevel {
  Read = 'READ',
  Write = 'WRITE'
}

export enum SourceAction {
  Browse = 'Browse',
  CreateChild = 'CreateChild',
  Delete = 'Delete',
  DeleteData = 'DeleteData',
  Execute = 'Execute',
  GenerateMockData = 'GenerateMockData',
  ImportData = 'ImportData',
  InsertData = 'InsertData',
  Inspect = 'Inspect',
  UpdateData = 'UpdateData',
  ViewContent = 'ViewContent',
  ViewDefinition = 'ViewDefinition',
  ViewGraph = 'ViewGraph',
  ViewRows = 'ViewRows'
}

export type SourceBackup = {
  __typename?: 'SourceBackup';
  Bytes: Scalars['Float']['output'];
  CreatedAt: Scalars['String']['output'];
  Database: Scalars['String']['output'];
  Id: Scalars['String']['output'];
  Label: Scalars['String']['output'];
  Plain: Scalars['Boolean']['output'];
  Scheduled: Scalars['Boolean']['output'];
  SchemaOnly: Scalars['Boolean']['output'];
  Uploaded: Scalars['Boolean']['output'];
};

export enum SourceCategory {
  Cache = 'Cache',
  Database = 'Database',
  FileStore = 'FileStore',
  ObjectStore = 'ObjectStore',
  Search = 'Search'
}

export type SourceConnection = {
  __typename?: 'SourceConnection';
  Database: Scalars['String']['output'];
  Hostname: Scalars['String']['output'];
  Id: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Port: Scalars['String']['output'];
  ReadOnly: Scalars['Boolean']['output'];
  SSLConfigured: Scalars['Boolean']['output'];
  SourceType: Scalars['String']['output'];
  Username: Scalars['String']['output'];
};

export type SourceConnectionField = {
  __typename?: 'SourceConnectionField';
  DefaultValue?: Maybe<Scalars['String']['output']>;
  Key: Scalars['String']['output'];
  Kind: SourceConnectionFieldKind;
  LabelKey: Scalars['String']['output'];
  PlaceholderKey?: Maybe<Scalars['String']['output']>;
  Required: Scalars['Boolean']['output'];
  Section: SourceConnectionFieldSection;
  SupportsOptions: Scalars['Boolean']['output'];
};

export enum SourceConnectionFieldKind {
  Boolean = 'Boolean',
  FilePath = 'FilePath',
  Password = 'Password',
  Text = 'Text'
}

export enum SourceConnectionFieldSection {
  Advanced = 'Advanced',
  Primary = 'Primary'
}

export type SourceConnectionTraits = {
  __typename?: 'SourceConnectionTraits';
  HostInputMode: SourceHostInputMode;
  HostInputURLParser: SourceHostInputUrlParser;
  SupportsCustomCAContent: Scalars['Boolean']['output'];
  Transport: SourceConnectionTransport;
};

export enum SourceConnectionTransport {
  Bridge = 'Bridge',
  File = 'File',
  Network = 'Network'
}

export type SourceContent = {
  __typename?: 'SourceContent';
  FileName: Scalars['String']['output'];
  IsBinary: Scalars['Boolean']['output'];
  MIMEType: Scalars['String']['output'];
  ModifiedAt?: Maybe<Scalars['String']['output']>;
  SizeBytes: Scalars['String']['output'];
  Text?: Maybe<Scalars['String']['output']>;
  Truncated: Scalars['Boolean']['output'];
};

export type SourceContract = {
  __typename?: 'SourceContract';
  BrowsePath: Array<SourceObjectKind>;
  DefaultObjectKind: SourceObjectKind;
  GraphScopeKind?: Maybe<SourceObjectKind>;
  Model: SourceModel;
  ObjectTypes: Array<SourceObjectType>;
  RootActions: Array<SourceAction>;
  Surfaces: Array<SourceSurface>;
};

export type SourceDatabase = {
  __typename?: 'SourceDatabase';
  Bytes?: Maybe<Scalars['Float']['output']>;
  CanAccess: Scalars['Boolean']['output'];
  Collate: Scalars['String']['output'];
  Current: Scalars['Boolean']['output'];
  Encoding: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Owner: Scalars['String']['output'];
};

export type SourceDatabaseHealth = {
  __typename?: 'SourceDatabaseHealth';
  Bytes: Scalars['Float']['output'];
  ForeignKeys: Array<SourceForeignKeyIssue>;
  Indexes: Array<SourceIndexIssue>;
  Sequences: Array<SourceSequenceIssue>;
  StatsSince?: Maybe<Scalars['String']['output']>;
  Tables: Array<SourceTableHealth>;
  WraparoundPercent: Scalars['Float']['output'];
};

export type SourceDiscoveryAdvancedDefault = {
  __typename?: 'SourceDiscoveryAdvancedDefault';
  Conditions: Array<SourceDiscoveryMetadataCondition>;
  DefaultValue: Scalars['String']['output'];
  Key: Scalars['String']['output'];
  MetadataKey: Scalars['String']['output'];
  ProviderTypes: Array<Scalars['String']['output']>;
  Value: Scalars['String']['output'];
};

export type SourceDiscoveryMetadataCondition = {
  __typename?: 'SourceDiscoveryMetadataCondition';
  Key: Scalars['String']['output'];
  Value: Scalars['String']['output'];
};

export type SourceDiscoveryPrefill = {
  __typename?: 'SourceDiscoveryPrefill';
  AdvancedDefaults: Array<SourceDiscoveryAdvancedDefault>;
};

export type SourceFieldConstraints = {
  __typename?: 'SourceFieldConstraints';
  AllowedValues: Array<Scalars['String']['output']>;
  CheckMax?: Maybe<Scalars['Float']['output']>;
  CheckMin?: Maybe<Scalars['Float']['output']>;
  /** Whether the database manages this field and explicit insert values must be omitted. */
  Computed: Scalars['Boolean']['output'];
  DefaultValue?: Maybe<Scalars['String']['output']>;
  ForeignKey?: Maybe<ForeignKeyDefinition>;
  Identity: Scalars['Boolean']['output'];
  Length?: Maybe<Scalars['Int']['output']>;
  MetadataFidelity: SourceMetadataFidelity;
  Name: Scalars['String']['output'];
  Nullable?: Maybe<Scalars['Boolean']['output']>;
  Precision?: Maybe<Scalars['Int']['output']>;
  Primary: Scalars['Boolean']['output'];
  Scale?: Maybe<Scalars['Int']['output']>;
  Type: Scalars['String']['output'];
  Unique: Scalars['Boolean']['output'];
};

export type SourceForeignKeyIssue = {
  __typename?: 'SourceForeignKeyIssue';
  Columns: Array<Scalars['String']['output']>;
  Fix: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Schema: Scalars['String']['output'];
  Table: Scalars['String']['output'];
};

export enum SourceHostInputMode {
  Hostname = 'Hostname',
  HostnameOrUrl = 'HostnameOrURL',
  None = 'None'
}

export enum SourceHostInputUrlParser {
  MongoSrv = 'MongoSRV',
  None = 'None',
  Postgres = 'Postgres'
}

export type SourceIndexIssue = {
  __typename?: 'SourceIndexIssue';
  Bytes: Scalars['Float']['output'];
  Definition: Scalars['String']['output'];
  Fix: Scalars['String']['output'];
  Kind: SourceIndexIssueKind;
  Name: Scalars['String']['output'];
  Schema: Scalars['String']['output'];
  Table: Scalars['String']['output'];
  Twin: Scalars['String']['output'];
};

export enum SourceIndexIssueKind {
  Duplicate = 'DUPLICATE',
  Invalid = 'INVALID',
  Unused = 'UNUSED'
}

export type SourceLoginInput = {
  AccessToken?: InputMaybe<Scalars['String']['input']>;
  Id?: InputMaybe<Scalars['String']['input']>;
  SourceType: Scalars['String']['input'];
  Values: Array<RecordInput>;
};

export type SourceLoginResponse = {
  __typename?: 'SourceLoginResponse';
  ConnectionId?: Maybe<Scalars['String']['output']>;
  Status: Scalars['Boolean']['output'];
};

export enum SourceMaintenanceAction {
  Analyze = 'ANALYZE',
  Reindex = 'REINDEX',
  Vacuum = 'VACUUM'
}

export enum SourceMetadataFidelity {
  Driver = 'Driver',
  Exact = 'Exact',
  Inferred = 'Inferred',
  Sampled = 'Sampled',
  Synthetic = 'Synthetic',
  Unknown = 'Unknown',
  Unsupported = 'Unsupported'
}

export type SourceMetadataTraits = {
  __typename?: 'SourceMetadataTraits';
  Columns: SourceMetadataFidelity;
  Constraints: SourceMetadataFidelity;
  Graph: SourceMetadataFidelity;
  SystemObjectFiltering: SourceMetadataFidelity;
};

export type SourceMockDataTraits = {
  __typename?: 'SourceMockDataTraits';
  SupportsRelationalDependencies: Scalars['Boolean']['output'];
};

export enum SourceModel {
  Document = 'Document',
  Graph = 'Graph',
  KeyValue = 'KeyValue',
  Object = 'Object',
  Relational = 'Relational',
  Search = 'Search'
}

export type SourceNameMatch = {
  __typename?: 'SourceNameMatch';
  Database: Scalars['String']['output'];
  Kind: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Schema: Scalars['String']['output'];
  Table: Scalars['String']['output'];
  Type: Scalars['String']['output'];
};

export type SourceNameSearch = {
  __typename?: 'SourceNameSearch';
  Errors: Array<Scalars['String']['output']>;
  Matches: Array<SourceNameMatch>;
};

export type SourceObject = {
  __typename?: 'SourceObject';
  Actions: Array<SourceAction>;
  HasChildren: Scalars['Boolean']['output'];
  Kind: SourceObjectKind;
  Metadata: Array<Record>;
  Name: Scalars['String']['output'];
  Path: Array<Scalars['String']['output']>;
  Ref: SourceObjectRef;
};

export type SourceObjectColumns = {
  __typename?: 'SourceObjectColumns';
  Columns: Array<Column>;
  Ref: SourceObjectRef;
};

export type SourceObjectDefinitionInput = {
  Columns: Array<ColumnDefinitionInput>;
  Name: Scalars['String']['input'];
  TableOptions?: InputMaybe<Array<RecordInput>>;
};

export enum SourceObjectKind {
  Collection = 'Collection',
  Database = 'Database',
  Function = 'Function',
  Index = 'Index',
  Item = 'Item',
  Key = 'Key',
  Procedure = 'Procedure',
  Schema = 'Schema',
  Sequence = 'Sequence',
  Table = 'Table',
  Trigger = 'Trigger',
  View = 'View'
}

export type SourceObjectRef = {
  __typename?: 'SourceObjectRef';
  Kind: SourceObjectKind;
  Locator: Scalars['String']['output'];
  Path: Array<Scalars['String']['output']>;
};

export type SourceObjectRefInput = {
  Kind: SourceObjectKind;
  Locator?: InputMaybe<Scalars['String']['input']>;
  Path: Array<Scalars['String']['input']>;
};

export type SourceObjectType = {
  __typename?: 'SourceObjectType';
  Actions: Array<SourceAction>;
  DataShape: DataShape;
  Kind: SourceObjectKind;
  PluralLabel: Scalars['String']['output'];
  SingularLabel: Scalars['String']['output'];
  Views: Array<SourceView>;
};

export type SourcePresentationTraits = {
  __typename?: 'SourcePresentationTraits';
  ProfileLabelStrategy: SourceProfileLabelStrategy;
  SchemaFidelity: SourceSchemaFidelity;
};

export type SourceProfile = {
  __typename?: 'SourceProfile';
  DisplayName: Scalars['String']['output'];
  Id: Scalars['String']['output'];
  IsEnvironmentDefined: Scalars['Boolean']['output'];
  SSLConfigured: Scalars['Boolean']['output'];
  Source: Scalars['String']['output'];
  SourceType: Scalars['String']['output'];
  Values: Array<Record>;
};

export enum SourceProfileLabelStrategy {
  Database = 'Database',
  Default = 'Default',
  Hostname = 'Hostname'
}

export type SourceProfileLoginInput = {
  Id: Scalars['String']['input'];
  Values?: InputMaybe<Array<RecordInput>>;
};

export type SourceProgress = {
  __typename?: 'SourceProgress';
  Bytes: Scalars['Float']['output'];
  Rows: Scalars['Float']['output'];
  RowsTotal: Scalars['Float']['output'];
  Share: Scalars['Float']['output'];
  Stage: SourceProgressStage;
  Statements: Scalars['Int']['output'];
  StatementsDone: Scalars['Int']['output'];
  Table: Scalars['String']['output'];
  Tables: Scalars['Int']['output'];
  TablesDone: Scalars['Int']['output'];
};

export enum SourceProgressStage {
  Compare = 'COMPARE',
  Copy = 'COPY',
  Delete = 'DELETE',
  Finish = 'FINISH',
  Read = 'READ',
  Structure = 'STRUCTURE',
  Write = 'WRITE'
}

export enum SourceQueryExplainMode {
  Explain = 'Explain',
  ExplainAnalyze = 'ExplainAnalyze',
  ExplainPipeline = 'ExplainPipeline',
  None = 'None'
}

export type SourceQuerySuggestion = {
  __typename?: 'SourceQuerySuggestion';
  category: Scalars['String']['output'];
  description: Scalars['String']['output'];
};

export type SourceQueryTraits = {
  __typename?: 'SourceQueryTraits';
  ExplainMode: SourceQueryExplainMode;
  SequentialPaginationOnly: Scalars['Boolean']['output'];
  SupportsAnalyze: Scalars['Boolean']['output'];
  SupportsMultiStatement: Scalars['Boolean']['output'];
  SupportsReadOnlyExecution: Scalars['Boolean']['output'];
  SupportsScripts: Scalars['Boolean']['output'];
  SupportsSqlImport: Scalars['Boolean']['output'];
  SupportsStreaming: Scalars['Boolean']['output'];
  SupportsSync: Scalars['Boolean']['output'];
  SupportsTools: Scalars['Boolean']['output'];
};

export type SourceRole = {
  __typename?: 'SourceRole';
  ConnectionLimit: Scalars['Int']['output'];
  CreateDatabase: Scalars['Boolean']['output'];
  CreateRole: Scalars['Boolean']['output'];
  Current: Scalars['Boolean']['output'];
  Login: Scalars['Boolean']['output'];
  MemberOf: Array<Scalars['String']['output']>;
  Name: Scalars['String']['output'];
  OwnsDatabases: Array<Scalars['String']['output']>;
  Replication: Scalars['Boolean']['output'];
  Superuser: Scalars['Boolean']['output'];
  ValidUntil?: Maybe<Scalars['String']['output']>;
};

export enum SourceRoleAction {
  Create = 'CREATE',
  Drop = 'DROP',
  Grant = 'GRANT',
  Password = 'PASSWORD',
  Revoke = 'REVOKE'
}

export type SourceRoleChangeInput = {
  Access?: InputMaybe<SourceAccessLevel>;
  Action: SourceRoleAction;
  Databases?: InputMaybe<Array<Scalars['String']['input']>>;
  Password?: InputMaybe<Scalars['String']['input']>;
  Role: Scalars['String']['input'];
};

export type SourceRoleChangeResult = {
  __typename?: 'SourceRoleChangeResult';
  Warnings: Array<Scalars['String']['output']>;
};

export type SourceRoleStatement = {
  __typename?: 'SourceRoleStatement';
  Database: Scalars['String']['output'];
  SQL: Scalars['String']['output'];
};

export type SourceSslMode = {
  __typename?: 'SourceSSLMode';
  aliases: Array<Scalars['String']['output']>;
  value: Scalars['String']['output'];
};

export type SourceSchedule = {
  __typename?: 'SourceSchedule';
  Clock: Scalars['String']['output'];
  ConnectionId: Scalars['String']['output'];
  Data?: Maybe<SourceScheduleData>;
  Databases: Array<Scalars['String']['output']>;
  Enabled: Scalars['Boolean']['output'];
  Every: Scalars['Int']['output'];
  Id: Scalars['String']['output'];
  KeepLast: Scalars['Int']['output'];
  Kind: SourceTaskKind;
  LastError: Scalars['String']['output'];
  LastRun?: Maybe<Scalars['String']['output']>;
  LastStatus?: Maybe<SourceTaskStatus>;
  LastTaskId: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  NextRun: Scalars['String']['output'];
  Source: Scalars['String']['output'];
  Structure: Scalars['Boolean']['output'];
  Target: Scalars['String']['output'];
  TargetConnectionId?: Maybe<Scalars['String']['output']>;
  Unit: SourceScheduleUnit;
  Weekday: Scalars['Int']['output'];
  Zone: Scalars['String']['output'];
};

export type SourceScheduleData = {
  __typename?: 'SourceScheduleData';
  Backup: Scalars['Boolean']['output'];
  Delete: Scalars['Boolean']['output'];
  Insert: Scalars['Boolean']['output'];
  Triggers: SourceSyncTriggerPolicy;
  Update: Scalars['Boolean']['output'];
};

export type SourceScheduleInput = {
  Clock?: InputMaybe<Scalars['String']['input']>;
  Every?: InputMaybe<Scalars['Int']['input']>;
  Id?: InputMaybe<Scalars['String']['input']>;
  KeepLast?: InputMaybe<Scalars['Int']['input']>;
  Name: Scalars['String']['input'];
  Task: SourceTaskInput;
  Unit: SourceScheduleUnit;
  Weekday?: InputMaybe<Scalars['Int']['input']>;
  Zone?: InputMaybe<Scalars['String']['input']>;
};

export enum SourceScheduleUnit {
  Day = 'DAY',
  Hours = 'HOURS',
  Week = 'WEEK'
}

export enum SourceSchemaFidelity {
  Exact = 'Exact',
  Sampled = 'Sampled'
}

export enum SourceScriptMode {
  DryRun = 'DRY_RUN',
  Separate = 'SEPARATE',
  Transaction = 'TRANSACTION'
}

export type SourceScriptResult = {
  __typename?: 'SourceScriptResult';
  Columns: Array<Scalars['String']['output']>;
  Command: Scalars['String']['output'];
  Rows: Array<Array<Maybe<Scalars['String']['output']>>>;
  Truncated: Scalars['Boolean']['output'];
};

export type SourceSequenceIssue = {
  __typename?: 'SourceSequenceIssue';
  Last: Scalars['String']['output'];
  Max: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Percent: Scalars['Float']['output'];
  Schema: Scalars['String']['output'];
};

export type SourceServerActivity = {
  __typename?: 'SourceServerActivity';
  CacheHitRatio: Scalars['Float']['output'];
  Connections: Scalars['Int']['output'];
  Limited: Scalars['Boolean']['output'];
  MaxConnections: Scalars['Int']['output'];
  Sessions: Array<SourceServerSession>;
  StartedAt: Scalars['String']['output'];
  Version: Scalars['String']['output'];
};

export type SourceServerSession = {
  __typename?: 'SourceServerSession';
  Application: Scalars['String']['output'];
  BlockedBy: Array<Scalars['Int']['output']>;
  Client: Scalars['String']['output'];
  Database: Scalars['String']['output'];
  Own: Scalars['Boolean']['output'];
  Pid: Scalars['Int']['output'];
  Query: Scalars['String']['output'];
  Seconds: Scalars['Float']['output'];
  StartedAt: Scalars['String']['output'];
  State: Scalars['String']['output'];
  User: Scalars['String']['output'];
  Wait: Scalars['String']['output'];
};

export type SourceSession = {
  __typename?: 'SourceSession';
  Database: Scalars['String']['output'];
  Id?: Maybe<Scalars['String']['output']>;
  SourceType: Scalars['String']['output'];
};

export type SourceSessionMetadata = {
  __typename?: 'SourceSessionMetadata';
  AliasMap: Array<Record>;
  Operators: Array<Scalars['String']['output']>;
  QueryLanguages: Array<Scalars['String']['output']>;
  SourceType: Scalars['String']['output'];
  TypeDefinitions: Array<TypeDefinition>;
};

export type SourceStatement = {
  __typename?: 'SourceStatement';
  CacheHitRatio: Scalars['Float']['output'];
  Calls: Scalars['Float']['output'];
  MaxMillis: Scalars['Float']['output'];
  MeanMillis: Scalars['Float']['output'];
  Query: Scalars['String']['output'];
  Rows: Scalars['Float']['output'];
  Share: Scalars['Float']['output'];
  TotalMillis: Scalars['Float']['output'];
  User: Scalars['String']['output'];
};

export enum SourceStatementOrder {
  Calls = 'CALLS',
  MeanTime = 'MEAN_TIME',
  TotalTime = 'TOTAL_TIME'
}

export type SourceStatementStats = {
  __typename?: 'SourceStatementStats';
  Installed: Scalars['Boolean']['output'];
  Loaded: Scalars['Boolean']['output'];
  Statements: Array<SourceStatement>;
};

export enum SourceSurface {
  Browser = 'Browser',
  Chat = 'Chat',
  Graph = 'Graph',
  Query = 'Query'
}

export enum SourceSyncChange {
  Alter = 'ALTER',
  Create = 'CREATE',
  Drop = 'DROP'
}

export type SourceSyncColumn = {
  __typename?: 'SourceSyncColumn';
  Key: Scalars['Boolean']['output'];
  Name: Scalars['String']['output'];
  Nullable: Scalars['Boolean']['output'];
  Text: Scalars['Boolean']['output'];
  Type: Scalars['String']['output'];
};

export type SourceSyncDifference = {
  __typename?: 'SourceSyncDifference';
  Change: SourceSyncChange;
  Id: Scalars['String']['output'];
  Kind: Scalars['String']['output'];
  Manual: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Schema: Scalars['String']['output'];
  Source: Scalars['String']['output'];
  Table: Scalars['String']['output'];
  Target: Scalars['String']['output'];
};

export type SourceSyncJob = {
  __typename?: 'SourceSyncJob';
  CreatedAt: Scalars['String']['output'];
  Error: Scalars['String']['output'];
  HasData: Scalars['Boolean']['output'];
  Id: Scalars['String']['output'];
  Progress?: Maybe<SourceProgress>;
  Seconds: Scalars['Float']['output'];
  Source: SourceSyncSide;
  Stage: SourceSyncStage;
  Statements: Scalars['Int']['output'];
  StatementsDone: Scalars['Int']['output'];
  Status: SourceSyncStatus;
  Tables: Array<SourceSyncTableProgress>;
  Target: SourceSyncSide;
  UpdatedAt: Scalars['String']['output'];
  Writing: Scalars['Boolean']['output'];
};

export type SourceSyncMaskInput = {
  Column: Scalars['String']['input'];
  Kind: SourceSyncMaskKind;
};

export enum SourceSyncMaskKind {
  Digits = 'DIGITS',
  Email = 'EMAIL',
  Hash = 'HASH',
  Name = 'NAME',
  Null = 'NULL'
}

export type SourceSyncNote = {
  __typename?: 'SourceSyncNote';
  Code: Scalars['String']['output'];
  Items: Array<Scalars['String']['output']>;
};

export type SourceSyncOptionsInput = {
  Backup: Scalars['Boolean']['input'];
  Delete: Scalars['Boolean']['input'];
  Insert: Scalars['Boolean']['input'];
  Tables?: InputMaybe<Array<Scalars['String']['input']>>;
  Triggers?: InputMaybe<SourceSyncTriggerPolicy>;
  Update: Scalars['Boolean']['input'];
};

export type SourceSyncPlan = {
  __typename?: 'SourceSyncPlan';
  Added: Array<Scalars['String']['output']>;
  Hash: Scalars['String']['output'];
  Items: Array<Scalars['String']['output']>;
  Mentioned: Array<Scalars['String']['output']>;
  Skipped: Array<SourceSyncSkippedItem>;
  Statements: Array<SourceSyncStatement>;
  Tables: Array<Scalars['String']['output']>;
};

export type SourceSyncProfile = {
  __typename?: 'SourceSyncProfile';
  Id: Scalars['String']['output'];
  Name: Scalars['String']['output'];
  Setup: Scalars['String']['output'];
  Source: SourceSyncSide;
  Target: SourceSyncSide;
};

export type SourceSyncQueryResult = {
  __typename?: 'SourceSyncQueryResult';
  Source: SourceSyncResultSet;
  Target: SourceSyncResultSet;
};

export type SourceSyncRelationInput = {
  Columns: Array<Scalars['String']['input']>;
  RefColumns: Array<Scalars['String']['input']>;
  RefSchema: Scalars['String']['input'];
  RefTable: Scalars['String']['input'];
  Schema: Scalars['String']['input'];
  Table: Scalars['String']['input'];
};

export type SourceSyncRequestInput = {
  Items?: InputMaybe<Array<Scalars['String']['input']>>;
  PlanHash?: InputMaybe<Scalars['String']['input']>;
  Subset?: InputMaybe<SourceSyncSubsetInput>;
  Tables?: InputMaybe<Array<SourceSyncTableInput>>;
  Write?: InputMaybe<SourceSyncOptionsInput>;
};

export type SourceSyncResultSet = {
  __typename?: 'SourceSyncResultSet';
  Columns: Array<Scalars['String']['output']>;
  Rows: Array<Array<Maybe<Scalars['String']['output']>>>;
  Truncated: Scalars['Boolean']['output'];
  Unmatched: Array<Scalars['Int']['output']>;
};

export type SourceSyncRow = {
  __typename?: 'SourceSyncRow';
  Change: SourceSyncChange;
  Source?: Maybe<Array<Maybe<Scalars['String']['output']>>>;
  Target?: Maybe<Array<Maybe<Scalars['String']['output']>>>;
};

export type SourceSyncRowPage = {
  __typename?: 'SourceSyncRowPage';
  Columns: Array<Scalars['String']['output']>;
  Key: Array<Scalars['String']['output']>;
  Next?: Maybe<Scalars['String']['output']>;
  Rows: Array<SourceSyncRow>;
};

export type SourceSyncSide = {
  __typename?: 'SourceSyncSide';
  ConnectionId: Scalars['String']['output'];
  Database: Scalars['String']['output'];
  Label: Scalars['String']['output'];
};

export type SourceSyncSideInput = {
  ConnectionId: Scalars['String']['input'];
  Database: Scalars['String']['input'];
};

export type SourceSyncSkippedItem = {
  __typename?: 'SourceSyncSkippedItem';
  Cause: Scalars['String']['output'];
  Id: Scalars['String']['output'];
  Reason: Scalars['String']['output'];
};

export enum SourceSyncStage {
  Compare = 'COMPARE',
  Delete = 'DELETE',
  Finish = 'FINISH',
  Structure = 'STRUCTURE',
  Write = 'WRITE'
}

export type SourceSyncStatement = {
  __typename?: 'SourceSyncStatement';
  AfterData: Scalars['Boolean']['output'];
  Destructive: Scalars['Boolean']['output'];
  Items: Array<Scalars['String']['output']>;
  OutsideTransaction: Scalars['Boolean']['output'];
  SQL: Scalars['String']['output'];
};

export enum SourceSyncStatus {
  Done = 'DONE',
  Failed = 'FAILED',
  Ready = 'READY',
  Running = 'RUNNING',
  Stopped = 'STOPPED'
}

export type SourceSyncSubsetInput = {
  ChildDepth: Scalars['Int']['input'];
  Relations?: InputMaybe<Array<SourceSyncRelationInput>>;
  Schema: Scalars['String']['input'];
  Table: Scalars['String']['input'];
  Where: Scalars['String']['input'];
};

export type SourceSyncTable = {
  __typename?: 'SourceSyncTable';
  Columns: Array<SourceSyncColumn>;
  Id: Scalars['String']['output'];
  InSource: Scalars['Boolean']['output'];
  InTarget: Scalars['Boolean']['output'];
  Keyed: Scalars['Boolean']['output'];
  Name: Scalars['String']['output'];
  Schema: Scalars['String']['output'];
  SourceBytes: Scalars['Float']['output'];
  SourceRows: Scalars['Int']['output'];
  TargetRows: Scalars['Int']['output'];
  Triggers: Array<Scalars['String']['output']>;
};

export type SourceSyncTableInput = {
  Columns?: InputMaybe<Array<Scalars['String']['input']>>;
  Masks?: InputMaybe<Array<SourceSyncMaskInput>>;
  Name: Scalars['String']['input'];
  Schema: Scalars['String']['input'];
  Where?: InputMaybe<Scalars['String']['input']>;
};

export type SourceSyncTableProgress = {
  __typename?: 'SourceSyncTableProgress';
  Backup: Scalars['String']['output'];
  Blocked: Scalars['Boolean']['output'];
  Compared: Scalars['Int']['output'];
  Deleted: Scalars['Int']['output'];
  Error: Scalars['String']['output'];
  Extra: Scalars['Int']['output'];
  Id: Scalars['String']['output'];
  Inserted: Scalars['Int']['output'];
  Keyed: Scalars['Boolean']['output'];
  Notes: Array<SourceSyncNote>;
  Ordinal: Scalars['Int']['output'];
  Skipped: Scalars['Int']['output'];
  State: Scalars['String']['output'];
  ToInsert: Scalars['Int']['output'];
  ToUpdate: Scalars['Int']['output'];
  Triggers: Array<Scalars['String']['output']>;
  Updated: Scalars['Int']['output'];
};

export enum SourceSyncTriggerPolicy {
  Disable = 'DISABLE',
  Run = 'RUN',
  Skip = 'SKIP'
}

export type SourceTableHealth = {
  __typename?: 'SourceTableHealth';
  Bytes: Scalars['Float']['output'];
  DeadRows: Scalars['Float']['output'];
  IndexBytes: Scalars['Float']['output'];
  LastAnalyze?: Maybe<Scalars['String']['output']>;
  LastVacuum?: Maybe<Scalars['String']['output']>;
  Name: Scalars['String']['output'];
  NeedsVacuum: Scalars['Boolean']['output'];
  Rows: Scalars['Float']['output'];
  Schema: Scalars['String']['output'];
};

export type SourceTask = {
  __typename?: 'SourceTask';
  CreatedAt: Scalars['String']['output'];
  Databases: Array<Scalars['String']['output']>;
  Detail: Scalars['String']['output'];
  Error: Scalars['String']['output'];
  Id: Scalars['String']['output'];
  Kind: SourceTaskKind;
  Scheduled: Scalars['Boolean']['output'];
  Source: Scalars['String']['output'];
  Status: SourceTaskStatus;
  Steps: Array<SourceTaskStep>;
  Target: Scalars['String']['output'];
  UpdatedAt: Scalars['String']['output'];
};

export type SourceTaskCounts = {
  __typename?: 'SourceTaskCounts';
  Deleted: Scalars['Float']['output'];
  Extra: Scalars['Float']['output'];
  Inserted: Scalars['Float']['output'];
  Structure: Scalars['Int']['output'];
  ToInsert: Scalars['Float']['output'];
  ToUpdate: Scalars['Float']['output'];
  Updated: Scalars['Float']['output'];
};

export type SourceTaskInput = {
  Action?: InputMaybe<SourceMaintenanceAction>;
  All?: InputMaybe<Scalars['Boolean']['input']>;
  BackupId?: InputMaybe<Scalars['String']['input']>;
  Confirmation?: InputMaybe<Scalars['String']['input']>;
  ConnectionId?: InputMaybe<Scalars['String']['input']>;
  Data?: InputMaybe<SourceSyncOptionsInput>;
  Exact?: InputMaybe<Scalars['Boolean']['input']>;
  Items: Array<SourceTaskItemInput>;
  KeepOwners?: InputMaybe<Scalars['Boolean']['input']>;
  Kind: SourceTaskKind;
  Mode?: InputMaybe<SourceScriptMode>;
  Plain?: InputMaybe<Scalars['Boolean']['input']>;
  Schema?: InputMaybe<Scalars['String']['input']>;
  SchemaOnly?: InputMaybe<Scalars['Boolean']['input']>;
  Script?: InputMaybe<Scalars['String']['input']>;
  StopOnError?: InputMaybe<Scalars['Boolean']['input']>;
  Structure?: InputMaybe<Scalars['Boolean']['input']>;
  Table?: InputMaybe<Scalars['String']['input']>;
  TargetConnectionId?: InputMaybe<Scalars['String']['input']>;
  Term?: InputMaybe<Scalars['String']['input']>;
};

export type SourceTaskItemInput = {
  ConnectionId: Scalars['String']['input'];
  Create?: InputMaybe<Scalars['Boolean']['input']>;
  Database: Scalars['String']['input'];
  Target?: InputMaybe<Scalars['String']['input']>;
};

export enum SourceTaskKind {
  Backup = 'BACKUP',
  Clone = 'CLONE',
  Maintain = 'MAINTAIN',
  Restore = 'RESTORE',
  Script = 'SCRIPT',
  Search = 'SEARCH',
  Sync = 'SYNC'
}

export enum SourceTaskStatus {
  Done = 'DONE',
  Failed = 'FAILED',
  Running = 'RUNNING',
  Stopped = 'STOPPED'
}

export type SourceTaskStep = {
  __typename?: 'SourceTaskStep';
  BackupId: Scalars['String']['output'];
  Bytes: Scalars['Float']['output'];
  Code: Scalars['String']['output'];
  Counts?: Maybe<SourceTaskCounts>;
  Create: Scalars['Boolean']['output'];
  Database: Scalars['String']['output'];
  Error: Scalars['String']['output'];
  Label: Scalars['String']['output'];
  Notes: Array<Scalars['String']['output']>;
  Progress?: Maybe<SourceProgress>;
  Results: Array<SourceScriptResult>;
  Search?: Maybe<SourceValueSearch>;
  Seconds: Scalars['Float']['output'];
  State: SourceTaskStepState;
  SyncJobId: Scalars['String']['output'];
  Target: Scalars['String']['output'];
};

export enum SourceTaskStepState {
  Done = 'DONE',
  Failed = 'FAILED',
  Pending = 'PENDING',
  Running = 'RUNNING',
  Skipped = 'SKIPPED',
  Stopped = 'STOPPED',
  Warning = 'WARNING'
}

export type SourceTraits = {
  __typename?: 'SourceTraits';
  Connection: SourceConnectionTraits;
  Metadata: SourceMetadataTraits;
  MockData: SourceMockDataTraits;
  Presentation: SourcePresentationTraits;
  Query: SourceQueryTraits;
};

export type SourceType = {
  __typename?: 'SourceType';
  Category: SourceCategory;
  ConnectionFields: Array<SourceConnectionField>;
  Connector: Scalars['String']['output'];
  Contract: SourceContract;
  DiscoveryPrefill: SourceDiscoveryPrefill;
  Id: Scalars['String']['output'];
  IsAWSManaged: Scalars['Boolean']['output'];
  Label: Scalars['String']['output'];
  SSLModes: Array<SourceSslMode>;
  Traits: SourceTraits;
};

export type SourceValueMatch = {
  __typename?: 'SourceValueMatch';
  Column: Scalars['String']['output'];
  Rows: Array<Scalars['String']['output']>;
  Schema: Scalars['String']['output'];
  Table: Scalars['String']['output'];
};

export type SourceValueSearch = {
  __typename?: 'SourceValueSearch';
  Matches: Array<SourceValueMatch>;
  Skipped: Array<Scalars['String']['output']>;
  Tables: Scalars['Int']['output'];
};

export enum SourceView {
  Binary = 'Binary',
  Graph = 'Graph',
  Grid = 'Grid',
  Json = 'JSON',
  Metadata = 'Metadata',
  Sql = 'SQL',
  Text = 'Text'
}

export type StatusResponse = {
  __typename?: 'StatusResponse';
  Status: Scalars['Boolean']['output'];
};

export type StorageUnitColumns = {
  __typename?: 'StorageUnitColumns';
  Columns: Array<Column>;
  StorageUnit: Scalars['String']['output'];
};

export type TableCreationCapabilities = {
  __typename?: 'TableCreationCapabilities';
  ClusteringKey: Scalars['Boolean']['output'];
  KeyValueType: Scalars['Boolean']['output'];
  OrderKey: Scalars['Boolean']['output'];
  PartitionKey: Scalars['Boolean']['output'];
  RequiresPrimaryKey: Scalars['Boolean']['output'];
};

export enum TypeCategory {
  Binary = 'binary',
  Boolean = 'boolean',
  Datetime = 'datetime',
  Json = 'json',
  Numeric = 'numeric',
  Other = 'other',
  Text = 'text'
}

export type TypeDefinition = {
  __typename?: 'TypeDefinition';
  category: TypeCategory;
  defaultLength?: Maybe<Scalars['Int']['output']>;
  defaultPrecision?: Maybe<Scalars['Int']['output']>;
  hasLength: Scalars['Boolean']['output'];
  hasPrecision: Scalars['Boolean']['output'];
  id: Scalars['String']['output'];
  insertFunc?: Maybe<Scalars['String']['output']>;
  label: Scalars['String']['output'];
  tableModel?: Maybe<Scalars['String']['output']>;
};

export type UpdateInfo = {
  __typename?: 'UpdateInfo';
  currentVersion: Scalars['String']['output'];
  latestVersion: Scalars['String']['output'];
  releaseURL: Scalars['String']['output'];
  updateAvailable: Scalars['Boolean']['output'];
};

export type WhereCondition = {
  And?: InputMaybe<OperationWhereCondition>;
  Atomic?: InputMaybe<AtomicWhereCondition>;
  Or?: InputMaybe<OperationWhereCondition>;
  Type: WhereConditionType;
};

export enum WhereConditionType {
  And = 'And',
  Atomic = 'Atomic',
  Or = 'Or'
}

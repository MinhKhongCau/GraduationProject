from seed.seeders.accounts import AccountSeeder
from seed.seeders.admin_catalog import (
    DimensionSeeder,
    OptionGroupSeeder,
    QuestionSeeder,
    SpecializationSeeder,
    TemplateSeeder,
)
from seed.seeders.expert_profiles import ExpertProfileSeeder
from seed.seeders.forum import ForumCommentSeeder, ForumPostSeeder


def all_seeders():
    """Every feature in dependency order; `--features all` runs them top to bottom."""
    return [
        AccountSeeder("patients", "Patient"),
        AccountSeeder("experts", "Expert"),
        SpecializationSeeder(),
        DimensionSeeder(),
        OptionGroupSeeder(),
        TemplateSeeder(),
        QuestionSeeder(),
        ExpertProfileSeeder(),
        ForumPostSeeder(),
        ForumCommentSeeder(),
    ]
